package ui

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"xiaomi-mic/internal/appicon"
	"xiaomi-mic/internal/atvv"
	"xiaomi-mic/internal/audio"
	"xiaomi-mic/internal/ble"
	"xiaomi-mic/internal/config"
	"xiaomi-mic/internal/core"
	"xiaomi-mic/internal/i18n"
	"xiaomi-mic/internal/keymap"
	"xiaomi-mic/internal/permissions"
	"xiaomi-mic/internal/updater"
)

const (
	TabOverview    = 0
	TabKeys        = 1
	TabPermissions = 2
	TabSettings    = 3
)

// AppUI manages the macOS menu bar tray icon, context menu, and popover panel.
type AppUI struct {
	ctrl *core.Controller

	mu       sync.Mutex
	tray     *mygo.Tray
	panel    *mygo.Window
	panelCtx *ui.Context

	unsubState  func()
	unsubLevel  func()
	unsubBtn    func()
	unsubActive func()

	pickApp func(title string) (string, error)

	trayCh          chan core.Snapshot
	trayStop        chan struct{}
	closed          atomic.Bool
	lastLevelActive atomic.Bool

	activityTimer *time.Timer
	activitySeq   uint64
	clipTimer     *time.Timer
	clipSeq       uint64
	lastClipCount uint64

	// Reactive UI signals (mutated only on UI main thread / ui.Context.Post).
	snap            *ui.Signal[core.Snapshot]
	lang            *ui.Signal[i18n.Lang]
	activeTab       *ui.Signal[int]
	selectedTrigger *ui.Signal[int]

	activeButton  *ui.Signal[keymap.RemoteButton]
	activeTrigger *ui.Signal[config.ButtonTrigger]

	levelNorm    *ui.Signal[float64]
	levelRMS     *ui.Signal[float64]
	levelActive  *ui.Signal[bool]
	levelClips   *ui.Signal[uint64]
	clippingWarn *ui.Signal[bool]

	volumeVal       *ui.Signal[float64]
	localMonitorVal *ui.Signal[bool]
	voiceModeVal    *ui.Signal[config.VoiceKeyMode]
	fnTapVal        *ui.Signal[bool]
	audioUIDVal     *ui.Signal[string]
	customMapVal    *ui.Signal[bool]

	launchLoginVal *ui.Signal[bool]
	showDockVal    *ui.Signal[bool]
	openLaunchVal  *ui.Signal[bool]
	autoReconnVal  *ui.Signal[bool]
	langSegVal     *ui.Signal[int]

	confirmResetKeys       *ui.Signal[bool]
	confirmForgetRemote    *ui.Signal[bool]
	confirmResetAll        *ui.Signal[bool]
	confirmUninstallDriver *ui.Signal[bool]

	lastTrayKind int
	lastTrayTip  string
}

// NewAppUI constructs an AppUI bound to ctrl and initializes reactive signals.
func NewAppUI(ctrl *core.Controller) *AppUI {
	initial := ctrl.Snapshot()
	a := &AppUI{
		ctrl:          ctrl,
		pickApp:       defaultPickApp,
		trayCh:        make(chan core.Snapshot, 1),
		trayStop:      make(chan struct{}),
		lastClipCount: initial.AudioLevel.ClippingCount,

		snap:            ui.NewSignalFunc(initial, nil),
		lang:            ui.NewSignal(initial.ResolvedLang),
		activeTab:       ui.NewSignal(TabOverview),
		selectedTrigger: ui.NewSignal(0),

		activeButton:  ui.NewSignal(keymap.RemoteButton("")),
		activeTrigger: ui.NewSignal(config.ButtonTrigger("")),

		levelNorm:    ui.NewSignal(initial.AudioLevel.Normalized),
		levelRMS:     ui.NewSignal(initial.AudioLevel.RMSdBFS),
		levelActive:  ui.NewSignal(initial.AudioLevel.Active),
		levelClips:   ui.NewSignal(initial.AudioLevel.ClippingCount),
		clippingWarn: ui.NewSignal(false),

		volumeVal:       ui.NewSignal(float64(initial.Config.OutputVolumePercent)),
		localMonitorVal: ui.NewSignal(initial.Config.LocalMonitorEnabled),
		voiceModeVal:    ui.NewSignal(initial.Config.VoiceKeyMode),
		fnTapVal:        ui.NewSignal(initial.Config.VoiceFnTapMode),
		audioUIDVal:     ui.NewSignal(initial.SelectedAudioUID),
		customMapVal:    ui.NewSignal(initial.Config.CustomMappingEnabled),

		launchLoginVal: ui.NewSignal(initial.StartupState.IsEnabled() || initial.Config.LaunchAtLogin),
		showDockVal:    ui.NewSignal(initial.Config.ShowDockIcon),
		openLaunchVal:  ui.NewSignal(initial.Config.OpenPanelAtLaunch),
		autoReconnVal:  ui.NewSignal(initial.Config.AutoReconnect),
		langSegVal:     ui.NewSignal(langToIndex(initial.Config.Language)),

		confirmResetKeys:       ui.NewSignal(false),
		confirmForgetRemote:    ui.NewSignal(false),
		confirmResetAll:        ui.NewSignal(false),
		confirmUninstallDriver: ui.NewSignal(false),
	}

	a.unsubState = ctrl.Subscribe(a.onControllerSnapshot)
	a.unsubLevel = ctrl.SubscribeLevel(a.onControllerLevel)
	a.unsubBtn = ctrl.SubscribeButtonActivity(a.onButtonActivity)
	return a
}

// Attach initializes the macOS menu bar tray icon inside mygo.App.WhenReady.
func (a *AppUI) Attach() error {
	snap := a.ctrl.Snapshot()
	a.applySnapshot(snap)
	_ = mygo.App.Dock.SetIcon(appicon.PNG())
	applyDockPolicy(snap.Config.ShowDockIcon)
	permissions.SyncMygoLocale(snap.ResolvedLang)

	a.ctrl.SetOnDockIconChange(func(show bool) {
		applyDockPolicy(show)
	})

	unsubActive := mygo.App.OnDidBecomeActive(func() {
		a.ctrl.RequestRefreshPermissions()
	})
	a.mu.Lock()
	a.unsubActive = unsubActive
	a.mu.Unlock()

	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "com.xiaomimic.tray",
		Icon:           trayIconForSnapshot(snap),
		IconIsTemplate: true,
		ToolTip:        trayToolTip(snap),
	})
	if err != nil {
		return err
	}

	a.mu.Lock()
	a.tray = tray
	a.lastTrayKind = trayIconKind(snap)
	a.lastTrayTip = trayToolTip(snap)
	a.mu.Unlock()

	tray.OnClick(a.TogglePanel)
	tray.OnRightClick(a.PopupContextMenu)

	go a.trayUpdateLoop()

	if snap.Config.OpenPanelAtLaunch {
		a.OpenPanelOnTab(TabOverview)
	}
	return nil
}

// Destroy tears down tray resources and stops subscriptions.
func (a *AppUI) Destroy() {
	if a.closed.Swap(true) {
		return
	}
	if a.unsubState != nil {
		a.unsubState()
	}
	if a.unsubLevel != nil {
		a.unsubLevel()
	}
	if a.unsubBtn != nil {
		a.unsubBtn()
	}

	a.mu.Lock()
	unsubActive := a.unsubActive
	a.unsubActive = nil
	if a.activityTimer != nil {
		a.activityTimer.Stop()
		a.activityTimer = nil
	}
	a.activitySeq++
	if a.clipTimer != nil {
		a.clipTimer.Stop()
		a.clipTimer = nil
	}
	a.clipSeq++
	a.mu.Unlock()
	if unsubActive != nil {
		unsubActive()
	}
	close(a.trayStop)

	a.mu.Lock()
	tray := a.tray
	panel := a.panel
	a.tray = nil
	a.panel = nil
	a.mu.Unlock()

	if panel != nil {
		panel.Close()
	}
	if tray != nil {
		tray.Destroy()
	}
}

// TogglePanel opens or closes the menubar popover panel.
func (a *AppUI) TogglePanel() {
	a.mu.Lock()
	panel := a.panel
	a.mu.Unlock()

	if panel != nil {
		panel.Close()
		return
	}
	a.OpenPanelOnTab(a.activeTab.Peek())
}

// OpenPanelOnTab opens the menubar popover panel (or focuses/switches tab if already open).
func (a *AppUI) OpenPanelOnTab(tab int) {
	if tab < TabOverview || tab > TabSettings {
		tab = TabOverview
	}

	a.mu.Lock()
	panel := a.panel
	tray := a.tray
	a.mu.Unlock()

	if panel != nil {
		panel.Update(func() {
			a.activeTab.Set(tab)
			a.applySnapshot(a.ctrl.Snapshot())
		})
		a.ctrl.RequestRefreshPermissions()
		go func() { _ = a.ctrl.RefreshAudioDevices() }()
		return
	}

	if tray == nil {
		return
	}

	a.activeTab.Set(tab)
	a.applySnapshot(a.ctrl.Snapshot())

	win := mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:         tray,
		Placement:    mygo.PlacementBottom,
		Gap:          6,
		Width:        400,
		Height:       560,
		Focusable:    true,
		Shadow:       true,
		Popover:      false,
		Vibrancy:     mygo.VibrancyPopover,
		CornerRadius: 14,
		Content:      ui.View(a.RenderPanel),
	})

	a.mu.Lock()
	a.panel = win
	a.mu.Unlock()

	win.OnClosed(func() {
		a.mu.Lock()
		if a.panel == win {
			a.panel = nil
		}
		a.mu.Unlock()
	})

	a.ctrl.RequestRefreshPermissions()
	go func() { _ = a.ctrl.RefreshAudioDevices() }()
}

// ClosePanel closes the popover panel if currently open.
func (a *AppUI) ClosePanel() {
	a.mu.Lock()
	panel := a.panel
	a.mu.Unlock()
	if panel != nil {
		panel.Close()
	}
}

// PopupContextMenu builds and pops up a localized native tray context menu.
func (a *AppUI) PopupContextMenu() {
	a.ClosePanel()
	a.mu.Lock()
	tray := a.tray
	a.mu.Unlock()
	if tray == nil {
		return
	}

	menu := a.buildContextMenu(a.ctrl.Snapshot(), false)
	tray.SetMenu(menu)
	defer tray.SetMenu(nil)
	tray.PopUpMenu()
}

func (a *AppUI) buildContextMenu(snap core.Snapshot, panelOpen bool) *mygo.Menu {
	lang := snap.ResolvedLang
	statusLabel := fmt.Sprintf("%s · %s", i18n.T(lang, "app.name"), remoteStatusText(lang, snap.Remote))
	if snap.Remote.Connected && snap.Remote.BatteryPercent != nil {
		statusLabel = fmt.Sprintf("%s (%d%%)", statusLabel, *snap.Remote.BatteryPercent)
	}

	panelLabel := i18n.T(lang, "tray.open_panel")
	if panelOpen {
		panelLabel = i18n.T(lang, "tray.close_panel")
	}

	items := []*mygo.MenuItem{
		{Label: statusLabel, Disabled: true},
		mygo.Separator(),
		{
			Label: panelLabel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.TogglePanel()
			},
		},
	}

	if snap.Remote.Connected || snap.Remote.Phase == ble.PhaseConnecting ||
		snap.Remote.Phase == ble.PhaseDiscovering || snap.Remote.Phase == ble.PhaseAwaitingCapabilities {
		items = append(items, &mygo.MenuItem{
			Label: i18n.T(lang, "tray.disconnect"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() { _ = a.ctrl.Disconnect() }()
			},
		})
	} else {
		items = append(items,
			&mygo.MenuItem{
				Label: i18n.T(lang, "tray.reconnect"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					go func() { _ = a.ctrl.ReconnectNow() }()
				},
			},
			&mygo.MenuItem{
				Label: i18n.T(lang, "overview.scan"),
				Click: func(*mygo.MenuItem, *mygo.Window) {
					go func() { _ = a.ctrl.StartScan() }()
				},
			},
		)
	}

	toneLabel := i18n.T(lang, "tray.play_test_tone")
	if snap.TestTonePlaying {
		toneLabel = i18n.T(lang, "tray.stop_test_tone")
	}

	var audioItems []*mygo.MenuItem
	if len(snap.AudioDevices) == 0 {
		audioItems = append(audioItems, &mygo.MenuItem{
			Label:    i18n.T(lang, "audio.no_devices"),
			Disabled: true,
		})
	} else {
		for _, dev := range snap.AudioDevices {
			d := dev
			lbl := d.Name
			if d.IsRecommended {
				lbl = fmt.Sprintf("%s (%s)", d.Name, i18n.T(lang, "common.recommended"))
			}
			audioItems = append(audioItems, &mygo.MenuItem{
				Label:   lbl,
				Type:    mygo.MenuItemRadio,
				Checked: d.UID == snap.SelectedAudioUID,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					go func() { _ = a.ctrl.SelectAudioDevice(d.UID) }()
				},
			})
		}
	}

	langSubmenu := []*mygo.MenuItem{
		{
			Label:   i18n.T(lang, "tray.language.system"),
			Type:    mygo.MenuItemRadio,
			Checked: snap.Config.Language == i18n.LangSystem,
			Click:   func(*mygo.MenuItem, *mygo.Window) { a.ctrl.SetLanguage(i18n.LangSystem) },
		},
		{
			Label:   i18n.T(lang, "tray.language.zh_hans"),
			Type:    mygo.MenuItemRadio,
			Checked: snap.Config.Language == i18n.LangZhHans,
			Click:   func(*mygo.MenuItem, *mygo.Window) { a.ctrl.SetLanguage(i18n.LangZhHans) },
		},
		{
			Label:   i18n.T(lang, "tray.language.en"),
			Type:    mygo.MenuItemRadio,
			Checked: snap.Config.Language == i18n.LangEn,
			Click:   func(*mygo.MenuItem, *mygo.Window) { a.ctrl.SetLanguage(i18n.LangEn) },
		},
	}

	launchChecked := snap.StartupState.IsEnabled() || snap.Config.LaunchAtLogin
	updateLabel := i18n.T(lang, "tray.check_updates")
	if snap.Update.Status == updater.StatusAvailable && snap.Update.Latest != nil {
		updateLabel = i18n.Tf(lang, "tray.update_available", snap.Update.Latest.Version)
	}

	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			Label:    toneLabel,
			Disabled: snap.Remote.Streaming || (!snap.TestTonePlaying && snap.SelectedAudioUID == ""),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() { _ = a.ctrl.ToggleTestTone() }()
			},
		},
		&mygo.MenuItem{
			Label:   i18n.T(lang, "tray.custom_key_mapping"),
			Type:    mygo.MenuItemCheckbox,
			Checked: snap.Config.CustomMappingEnabled,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.ctrl.SetCustomMappingEnabled(!snap.Config.CustomMappingEnabled)
			},
		},
		&mygo.MenuItem{
			Label:   i18n.T(lang, "tray.output_device"),
			Submenu: audioItems,
		},
	)
	if !snap.HasVirtualAudioChannel && snap.BundledDriver.BundledAvailable &&
		snap.DriverPhase != audio.DriverPhaseInstalling && snap.DriverPhase != audio.DriverPhaseUninstalling {
		items = append(items, &mygo.MenuItem{
			Label: i18n.T(lang, "tray.install_driver"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() { _ = a.ctrl.InstallVirtualAudioDriver() }()
			},
		})
	}
	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			Label:   i18n.T(lang, "tray.language"),
			Submenu: langSubmenu,
		},
		&mygo.MenuItem{
			Label:   i18n.T(lang, "tray.launch_at_login"),
			Type:    mygo.MenuItemCheckbox,
			Checked: launchChecked,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() { _ = a.ctrl.SetLaunchAtLogin(!launchChecked) }()
			},
		},
		&mygo.MenuItem{
			Label: i18n.T(lang, "tray.check_permissions"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.OpenPanelOnTab(TabPermissions)
			},
		},
		&mygo.MenuItem{
			Label: updateLabel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.OpenPanelOnTab(TabSettings)
				if snap.Update.Status != updater.StatusAvailable &&
					snap.Update.Status != updater.StatusChecking &&
					snap.Update.Status != updater.StatusDownloading &&
					snap.Update.Status != updater.StatusInstalling {
					a.ctrl.CheckForUpdates(false)
				}
			},
		},
		mygo.Separator(),
		&mygo.MenuItem{
			Label: i18n.T(lang, "tray.quit"),
			Role:  mygo.RoleQuit,
		},
	)
	return mygo.NewMenu(items)
}

func (a *AppUI) onControllerSnapshot(snap core.Snapshot) {
	if a.closed.Load() {
		return
	}
	// Coalesce latest snapshot for tray icon/tooltip updates.
	select {
	case a.trayCh <- snap:
	default:
		select {
		case <-a.trayCh:
		default:
		}
		select {
		case a.trayCh <- snap:
		default:
		}
	}

	a.postUI(func() {
		a.applySnapshot(snap)
	})
}

func (a *AppUI) onControllerLevel(lvl audio.LevelSnapshot) {
	if a.closed.Load() {
		return
	}
	// Skip duplicate idle updates so silent frames trigger zero UI redraws.
	if !lvl.Active && !a.lastLevelActive.Swap(false) {
		return
	}
	if lvl.Active {
		a.lastLevelActive.Store(true)
	}
	a.postUI(func() {
		a.applyLevel(lvl)
	})
}

func (a *AppUI) onButtonActivity(act core.ButtonActivity) {
	if a.closed.Load() || act.Button == "" {
		return
	}
	posted := a.postUI(func() {
		if act.Trigger != "" {
			a.activeButton.Set(act.Button)
			a.activeTrigger.Set(act.Trigger)
		} else if act.Pressed || a.activeButton.Peek() != act.Button {
			a.activeButton.Set(act.Button)
			a.activeTrigger.Set("")
		}
	})
	if !posted {
		return
	}

	a.mu.Lock()
	if a.closed.Load() {
		a.mu.Unlock()
		return
	}
	if a.activityTimer != nil {
		a.activityTimer.Stop()
	}
	a.activitySeq++
	seq := a.activitySeq
	a.activityTimer = time.AfterFunc(1200*time.Millisecond, func() {
		a.mu.Lock()
		stale := a.closed.Load() || a.activitySeq != seq
		if !stale {
			a.activityTimer = nil
		}
		a.mu.Unlock()
		if stale {
			return
		}
		a.postUI(func() {
			a.mu.Lock()
			stillCurrent := !a.closed.Load() && a.activitySeq == seq
			a.mu.Unlock()
			if !stillCurrent {
				return
			}
			a.activeButton.Set("")
			a.activeTrigger.Set("")
		})
	})
	a.mu.Unlock()
}

func (a *AppUI) postUI(fn func()) bool {
	if a.closed.Load() {
		return false
	}
	a.mu.Lock()
	panel := a.panel
	ctx := a.panelCtx
	a.mu.Unlock()

	if panel != nil {
		panel.Update(func() {
			if !a.closed.Load() {
				fn()
			}
		})
		return true
	}
	if ctx != nil {
		ctx.Post(func() {
			if !a.closed.Load() {
				fn()
			}
		})
		return true
	}
	return false
}

func (a *AppUI) applySnapshot(snap core.Snapshot) {
	a.snap.Set(snap)
	a.lang.Set(snap.ResolvedLang)
	a.volumeVal.Set(float64(snap.Config.OutputVolumePercent))
	a.localMonitorVal.Set(snap.Config.LocalMonitorEnabled)
	a.voiceModeVal.Set(snap.Config.VoiceKeyMode)
	a.fnTapVal.Set(snap.Config.VoiceFnTapMode)
	a.audioUIDVal.Set(snap.SelectedAudioUID)
	a.customMapVal.Set(snap.Config.CustomMappingEnabled)
	a.launchLoginVal.Set(snap.StartupState.IsEnabled() || snap.Config.LaunchAtLogin)
	a.showDockVal.Set(snap.Config.ShowDockIcon)
	a.openLaunchVal.Set(snap.Config.OpenPanelAtLaunch)
	a.autoReconnVal.Set(snap.Config.AutoReconnect)
	a.langSegVal.Set(langToIndex(snap.Config.Language))
	a.applyLevel(snap.AudioLevel)
}

func (a *AppUI) applyLevel(lvl audio.LevelSnapshot) {
	a.levelNorm.Set(lvl.Normalized)
	a.levelRMS.Set(lvl.RMSdBFS)
	a.levelActive.Set(lvl.Active)
	a.levelClips.Set(lvl.ClippingCount)

	if lvl.Active && lvl.ClippingCount > a.lastClipCount {
		a.lastClipCount = lvl.ClippingCount
		a.triggerClippingWarn()
	} else if lvl.ClippingCount != a.lastClipCount {
		a.lastClipCount = lvl.ClippingCount
	}
}

func (a *AppUI) triggerClippingWarn() {
	a.clippingWarn.Set(true)
	a.mu.Lock()
	if a.closed.Load() {
		a.mu.Unlock()
		return
	}
	if a.clipTimer != nil {
		a.clipTimer.Stop()
	}
	a.clipSeq++
	seq := a.clipSeq
	a.clipTimer = time.AfterFunc(3*time.Second, func() {
		a.mu.Lock()
		stale := a.closed.Load() || a.clipSeq != seq
		if !stale {
			a.clipTimer = nil
		}
		a.mu.Unlock()
		if stale {
			return
		}
		a.postUI(func() {
			a.mu.Lock()
			stillCurrent := !a.closed.Load() && a.clipSeq == seq
			a.mu.Unlock()
			if !stillCurrent {
				return
			}
			a.clippingWarn.Set(false)
		})
	})
	a.mu.Unlock()
}

func (a *AppUI) clearClippingWarn() {
	a.mu.Lock()
	if a.clipTimer != nil {
		a.clipTimer.Stop()
		a.clipTimer = nil
	}
	a.clipSeq++
	a.mu.Unlock()
	a.clippingWarn.Set(false)
}

func defaultPickApp(title string) (string, error) {
	if !mygo.App.IsReady() {
		return "", nil
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:       title,
		DefaultPath: "/Applications",
		Filters: []mygo.FileFilter{
			{Name: "Applications", Extensions: []string{"app"}},
		},
		TreatPackagesAsDirectories: false,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func (a *AppUI) trayUpdateLoop() {
	for {
		select {
		case <-a.trayStop:
			return
		case snap := <-a.trayCh:
			if a.closed.Load() {
				return
			}
			kind := trayIconKind(snap)
			tip := trayToolTip(snap)
			a.mu.Lock()
			tray := a.tray
			kindChanged := kind != a.lastTrayKind
			tipChanged := tip != a.lastTrayTip
			a.mu.Unlock()
			if tray == nil || (!kindChanged && !tipChanged) {
				continue
			}
			mygo.RunOnMain(func() {
				if a.closed.Load() {
					return
				}
				if kindChanged {
					_ = tray.SetIcon(trayIconForKind(kind), true)
				}
				if tipChanged {
					tray.SetToolTip(tip)
				}
				a.mu.Lock()
				a.lastTrayKind = kind
				a.lastTrayTip = tip
				a.mu.Unlock()
			})
		}
	}
}

func applyDockPolicy(show bool) {
	if show {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
	} else {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
}

const (
	trayKindIdle      = 0
	trayKindConnected = 1
	trayKindStreaming = 2
)

func trayIconKind(snap core.Snapshot) int {
	if snap.Remote.Streaming {
		return trayKindStreaming
	}
	if snap.Remote.Connected {
		return trayKindConnected
	}
	return trayKindIdle
}

func trayIconForKind(kind int) []byte {
	switch kind {
	case trayKindStreaming:
		return TrayIconStreaming()
	case trayKindConnected:
		return TrayIconConnected()
	default:
		return TrayIconIdle()
	}
}

func trayIconForSnapshot(snap core.Snapshot) []byte {
	return trayIconForKind(trayIconKind(snap))
}

func trayToolTip(snap core.Snapshot) string {
	lang := snap.ResolvedLang
	status := remoteStatusText(lang, snap.Remote)
	parts := []string{i18n.T(lang, "app.name"), status}
	if snap.Remote.Connected && snap.Remote.BatteryPercent != nil {
		parts = append(parts, fmt.Sprintf("%d%%", *snap.Remote.BatteryPercent))
	}
	return strings.Join(parts, " — ")
}

func remoteStatusText(lang i18n.Lang, r ble.DeviceState) string {
	if r.Streaming {
		return i18n.T(lang, "status.streaming")
	}
	switch r.Phase {
	case ble.PhaseReady:
		return i18n.T(lang, "status.connected")
	case ble.PhaseScanning:
		return i18n.T(lang, "status.scanning")
	case ble.PhaseConnecting:
		return i18n.T(lang, "status.connecting")
	case ble.PhaseDiscovering, ble.PhaseAwaitingCapabilities:
		return i18n.T(lang, "status.initializing")
	case ble.PhaseWaitingReconnect:
		return i18n.T(lang, "status.reconnecting")
	case ble.PhaseBluetoothDenied:
		return i18n.T(lang, "status.bluetooth_denied")
	case ble.PhaseWaitingBluetoothPower:
		if r.Power == ble.PowerOff {
			return i18n.T(lang, "status.bluetooth_off")
		}
		return i18n.T(lang, "status.disconnected")
	default:
		return i18n.T(lang, "status.disconnected")
	}
}

func remoteModelName(lang i18n.Lang, model atvv.RemoteModel, rawName string) string {
	switch model {
	case atvv.ModelRC001:
		return i18n.T(lang, "remote.model.rc001")
	case atvv.ModelRC003:
		return i18n.T(lang, "remote.model.rc003")
	default:
		if strings.TrimSpace(rawName) != "" {
			return rawName
		}
		return i18n.T(lang, "remote.model.unknown")
	}
}

func langToIndex(lang i18n.Lang) int {
	switch lang {
	case i18n.LangZhHans:
		return 1
	case i18n.LangEn:
		return 2
	default:
		return 0
	}
}

func indexToLang(idx int) i18n.Lang {
	switch idx {
	case 1:
		return i18n.LangZhHans
	case 2:
		return i18n.LangEn
	default:
		return i18n.LangSystem
	}
}
