package ui

import (
	"bytes"
	"context"
	"image/png"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"xiaomi-mic/internal/atvv"
	"xiaomi-mic/internal/audio"
	"xiaomi-mic/internal/ble"
	"xiaomi-mic/internal/config"
	"xiaomi-mic/internal/core"
	"xiaomi-mic/internal/hid"
	"xiaomi-mic/internal/i18n"
	"xiaomi-mic/internal/input"
	"xiaomi-mic/internal/keymap"
	"xiaomi-mic/internal/permissions"
	"xiaomi-mic/internal/startup"
	"xiaomi-mic/internal/updater"
)

type stubBLE struct {
	cb    ble.Callbacks
	state ble.DeviceState
}

func (s *stubBLE) UpdateCallbacks(cb ble.Callbacks) { s.cb = cb }
func (s *stubBLE) State() ble.DeviceState           { return s.state.Clone() }
func (s *stubBLE) Start() error                     { return nil }
func (s *stubBLE) Stop()                            {}
func (s *stubBLE) Close() error                     { return nil }
func (s *stubBLE) StartScan() error                 { return nil }
func (s *stubBLE) StopScan() error                  { return nil }
func (s *stubBLE) Connect(string) error             { return nil }
func (s *stubBLE) ReconnectNow() error              { return nil }
func (s *stubBLE) Disconnect() error                { return nil }
func (s *stubBLE) ForgetDevice() error              { return nil }
func (s *stubBLE) RefreshBattery() error            { return nil }
func (s *stubBLE) SetAutoReconnect(bool)            {}
func (s *stubBLE) SetSavedPeripheral(string, string, atvv.RemoteModel) {
}

type stubAudio struct {
	mu      sync.Mutex
	devices []audio.DeviceInfo
	sel     *audio.DeviceInfo
	vol     int
	onLevel func(audio.LevelSnapshot)
}

func (a *stubAudio) ListDevices() ([]audio.DeviceInfo, error) { return a.devices, nil }
func (a *stubAudio) SelectDevice(uid string) error {
	for _, d := range a.devices {
		if d.UID == uid {
			cp := d
			a.sel = &cp
		}
	}
	return nil
}
func (a *stubAudio) SelectedDevice() *audio.DeviceInfo       { return a.sel }
func (a *stubAudio) SetVolumePercent(p int)                  { a.vol = p }
func (a *stubAudio) VolumePercent() int                      { return a.vol }
func (a *stubAudio) SetLocalMonitor(bool) error { return nil }
func (a *stubAudio) OnLevelChange(fn func(audio.LevelSnapshot)) {
	a.mu.Lock()
	a.onLevel = fn
	a.mu.Unlock()
}
func (a *stubAudio) emitLevel(lvl audio.LevelSnapshot) {
	a.mu.Lock()
	fn := a.onLevel
	a.mu.Unlock()
	if fn != nil {
		fn(lvl)
	}
}
func (a *stubAudio) OnDevicesChange(func())                    {}
func (a *stubAudio) BeginVoiceSession(uint64)                {}
func (a *stubAudio) EnqueueVoicePCM(uint64, []int16)         {}
func (a *stubAudio) EndVoiceSessionDrain(uint64, time.Duration) {
}
func (a *stubAudio) ForceStopVoiceSession(uint64) {}
func (a *stubAudio) PlayTestTone() error          { return nil }
func (a *stubAudio) StopTestTone()                {}
func (a *stubAudio) IsTestTonePlaying() bool      { return false }
func (a *stubAudio) Close() error                 { return nil }

type stubHID struct {
	mu       sync.Mutex
	onReport func([]uint16)
}

func (h *stubHID) SetCallbacks(onReport func([]uint16), _ func(hid.Status)) {
	h.mu.Lock()
	h.onReport = onReport
	h.mu.Unlock()
}
func (h *stubHID) emitReport(usages []uint16) {
	h.mu.Lock()
	fn := h.onReport
	h.mu.Unlock()
	if fn != nil {
		fn(usages)
	}
}
func (*stubHID) Start() error                                               { return nil }
func (*stubHID) Stop()                                                      {}
func (*stubHID) Close() error                                               { return nil }
func (*stubHID) Status() hid.Status                                         { return hid.Status{Mode: hid.CaptureInactive} }
func (*stubHID) ApplyVoiceKeyMapping(config.VoiceKeyMode, bool, bool) error { return nil }
func (*stubHID) RestoreVoiceKeyMapping() error                              { return nil }

type stubInjector struct{}

func (stubInjector) Execute(config.ButtonBinding) error       { return nil }
func (stubInjector) SendModifierState(uint16, uint64, bool) error { return nil }
func (stubInjector) SendModifierTap(uint16, uint64) error   { return nil }

type stubPerms struct{ snap permissions.Snapshot }

func (p stubPerms) Probe() permissions.Snapshot        { return p.snap }
func (p stubPerms) Request(permissions.Kind) bool      { return true }
func (p stubPerms) OpenSettings(permissions.Kind) error { return nil }

type stubStartup struct{ state startup.State }

func (s stubStartup) Status() startup.State            { return s.state }
func (s stubStartup) SetEnabled(bool) (startup.State, error) { return s.state, nil }
func (s stubStartup) OpenLoginItemsSettings() error    { return nil }

func newTestController(t *testing.T, lang i18n.Lang) *core.Controller {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.Language = lang
	if err := config.SaveTo(cfgPath, cfg); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	ctrl := core.NewControllerWithDeps(cfgPath, core.Deps{
		BLE: &stubBLE{
			state: ble.DeviceState{
				Phase:      ble.PhaseStopped,
				Power:      ble.PowerOn,
				Model:      atvv.ModelUnknown,
				PowerState: atvv.PowerStateUnknown,
			},
		},
		Audio: &stubAudio{
			devices: []audio.DeviceInfo{
				{ID: 1, UID: "virtual-bridge", Name: "MiRemoteVBridge", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true},
			},
			vol: 100,
		},
		HID:   &stubHID{},
		Input: stubInjector{},
		Permissions: stubPerms{snap: permissions.Snapshot{
			Bluetooth:       permissions.StatusGranted,
			InputMonitoring: permissions.StatusNotDetermined,
			Accessibility:   permissions.StatusGranted,
			Microphone:      permissions.StatusGranted,
		}},
		Startup: stubStartup{state: startup.StateNotRegistered},
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("ctrl.Start: %v", err)
	}
	t.Cleanup(func() { _ = ctrl.Close() })
	return ctrl
}

func TestTrayIconsDecodeAndDiffer(t *testing.T) {
	icons := []struct {
		name string
		data []byte
	}{
		{"idle", TrayIconIdle()},
		{"connected", TrayIconConnected()},
		{"streaming", TrayIconStreaming()},
	}

	for _, ic := range icons {
		if len(ic.data) == 0 {
			t.Fatalf("%s icon bytes empty", ic.name)
		}
		img, err := png.Decode(bytes.NewReader(ic.data))
		if err != nil {
			t.Fatalf("%s png.Decode: %v", ic.name, err)
		}
		b := img.Bounds()
		if b.Dx() != 36 || b.Dy() != 36 {
			t.Fatalf("%s dimensions = %dx%d, want 36x36", ic.name, b.Dx(), b.Dy())
		}
		nonZero := 0
		for y := 0; y < 36; y++ {
			for x := 0; x < 36; x++ {
				_, _, _, a := img.At(x, y).RGBA()
				if a > 0 {
					nonZero++
				}
			}
		}
		if nonZero == 0 {
			t.Fatalf("%s icon has no opaque pixels", ic.name)
		}
	}

	if bytes.Equal(icons[0].data, icons[1].data) {
		t.Fatal("idle and connected icons should differ")
	}
	if bytes.Equal(icons[1].data, icons[2].data) {
		t.Fatal("connected and streaming icons should differ")
	}
	if bytes.Equal(icons[0].data, icons[2].data) {
		t.Fatal("idle and streaming icons should differ")
	}
}

func TestPanelNavigationAndLiveLanguageSwitch(t *testing.T) {
	ctrl := newTestController(t, i18n.LangEn)
	appUI := NewAppUI(ctrl)
	t.Cleanup(appUI.Destroy)

	tt := ui.NewTester(appUI.RenderPanel, 400, 560)

	// Overview tab renders cleanly in English.
	if !tt.HasText("Remote Control") || !tt.HasText("Audio Bridge") {
		t.Fatalf("expected Overview sections in English, got %q", tt.Texts())
	}
	if !tt.HasText("1 Perm") {
		t.Fatalf("expected permission warning badge in header, got %q", tt.Texts())
	}

	// Switch to Keys tab & toggle Custom Key Mapping.
	if err := tt.Click("Keys"); err != nil {
		t.Fatalf("Click Keys: %v", err)
	}
	if !tt.HasText("Enable Custom Key Mapping") {
		t.Fatalf("expected Keys tab content, got %q", tt.Texts())
	}
	if err := tt.Click("Enable Custom Key Mapping"); err != nil {
		t.Fatalf("Click Enable Custom Key Mapping: %v", err)
	}
	if !tt.HasText("Single Press") || !tt.HasText("Power") {
		t.Fatalf("expected custom mapping controls after enabling, got %q", tt.Texts())
	}

	// Switch to Permissions tab.
	if err := tt.Click("Permissions"); err != nil {
		t.Fatalf("Click Permissions: %v", err)
	}
	if !tt.HasText("Input Monitoring") || !tt.HasText("Guide & Grant") {
		t.Fatalf("expected Permissions tab content, got %q", tt.Texts())
	}

	// Switch to Settings tab and switch language live to zh-Hans.
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("Click Settings: %v", err)
	}
	if !tt.HasText("Launch at Login") {
		t.Fatalf("expected Settings tab content, got %q", tt.Texts())
	}

	if err := tt.Click("简体中文"); err != nil {
		t.Fatalf("Click 简体中文: %v", err)
	}
	tt.Frame()

	if !tt.HasText("开机自动启动") || !tt.HasText("界面语言") || !tt.HasText("设备") {
		t.Fatalf("expected live Chinese UI update, got %q", tt.Texts())
	}

	// Switch back to English live.
	if err := tt.Click("English"); err != nil {
		t.Fatalf("Click English: %v", err)
	}
	tt.Frame()

	if !tt.HasText("Launch at Login") || !tt.HasText("Overview") {
		t.Fatalf("expected live English UI update, got %q", tt.Texts())
	}

	// Verify context menu builds cleanly in both languages.
	menu := appUI.buildContextMenu(ctrl.Snapshot(), false)
	if len(menu.Items()) == 0 {
		t.Fatal("expected non-empty tray context menu")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

func TestPanelDestructiveDialogsAndCustomKeyBindings(t *testing.T) {
	ctrl := newTestController(t, i18n.LangEn)
	ctrl.SetCustomMappingEnabled(true)
	ctrl.SetButtonBinding(string(keymap.ButtonOK), config.TriggerSingle, config.ButtonBinding{
		Action:  config.ActionOpenApp,
		AppPath: "/Applications/Safari.app",
	})
	ctrl.SetButtonBinding(string(keymap.ButtonMenu), config.TriggerSingle, config.ButtonBinding{
		Action: config.ActionCustomShortcut,
		Shortcut: &config.CustomShortcut{
			KeyCode:   input.KeyCodeC,
			Modifiers: input.ModCommand,
			Label:     "⌘C",
		},
	})

	appUI := NewAppUI(ctrl)
	t.Cleanup(appUI.Destroy)

	tt := ui.NewTester(appUI.RenderPanel, 400, 560)
	if err := tt.Click("Keys"); err != nil {
		t.Fatalf("Click Keys: %v", err)
	}
	// Check inline custom shortcut modifier pills & open_app input rendered.
	if !tt.HasText("⌘") || !tt.HasText("C") {
		t.Fatalf("expected custom shortcut inline editor, got %q", tt.Texts())
	}

	// Scroll down to Restore Defaults and test confirmation dialog.
	tt.Scroll(ui.Point{X: 200, Y: 300}, 0, -800)
	if err := tt.Click("Restore Defaults"); err != nil {
		tt.Scroll(ui.Point{X: 200, Y: 300}, 0, 1600)
		if err := tt.Click("Restore Defaults"); err != nil {
			t.Fatalf("Click Restore Defaults: %v", err)
		}
	}
	if !tt.HasText("Restore Default Key Mappings?") {
		t.Fatalf("expected confirmation AlertDialog, got %q", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Click Cancel: %v", err)
	}
	if ctrl.Snapshot().Config.ButtonBindings[string(keymap.ButtonOK)][config.TriggerSingle].Action != config.ActionOpenApp {
		t.Fatal("Cancel should not reset bindings")
	}

	if err := tt.Click("Restore Defaults"); err != nil {
		t.Fatalf("Click Restore Defaults again: %v", err)
	}
	if err := tt.Click("Confirm"); err != nil {
		t.Fatalf("Click Confirm: %v", err)
	}
	if got := ctrl.Snapshot().Config.ButtonBindings[string(keymap.ButtonOK)][config.TriggerSingle].Action; got != config.ActionReturn {
		t.Fatalf("after confirm, OK action = %q, want %q", got, config.ActionReturn)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

type syncStubPerms struct {
	mu   sync.Mutex
	snap permissions.Snapshot
}

func (p *syncStubPerms) Probe() permissions.Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snap
}
func (p *syncStubPerms) Request(permissions.Kind) bool      { return true }
func (p *syncStubPerms) OpenSettings(permissions.Kind) error { return nil }

func TestVirtualAudioAndBluetoothPermissionGuidanceUI(t *testing.T) {
	// 1. MiRemoteV 2ch ready caption & Bluetooth granted -> no missing banners.
	cfgPath1 := filepath.Join(t.TempDir(), "config.json")
	ctrlReady := core.NewControllerWithDeps(cfgPath1, core.Deps{
		BLE: &stubBLE{state: ble.DeviceState{Phase: ble.PhaseStopped, Power: ble.PowerOn}},
		Audio: &stubAudio{
			devices: []audio.DeviceInfo{
				{
					ID:             1,
					UID:            "MiRemoteV2ch_UID",
					Name:           "MiRemoteV 2ch",
					OutputChannels: 2,
					InputChannels:  2,
					IsVirtual:      true,
					IsRecommended:  true,
					ChannelKind:    audio.ChannelMiRemoteV2ch,
				},
			},
			vol: 100,
		},
		HID:   &stubHID{},
		Input: stubInjector{},
		Permissions: &syncStubPerms{snap: permissions.Snapshot{
			Bluetooth:       permissions.StatusGranted,
			InputMonitoring: permissions.StatusGranted,
			Accessibility:   permissions.StatusGranted,
			Microphone:      permissions.StatusGranted,
		}},
		Startup: stubStartup{state: startup.StateNotRegistered},
	})
	if err := ctrlReady.Start(); err != nil {
		t.Fatalf("ctrlReady.Start: %v", err)
	}
	defer func() { _ = ctrlReady.Close() }()

	cfgReady := ctrlReady.Snapshot().Config
	cfgReady.Language = i18n.LangEn
	ctrlReady.SetLanguage(i18n.LangEn)

	appReady := NewAppUI(ctrlReady)
	defer appReady.Destroy()
	ttReady := ui.NewTester(appReady.RenderPanel, 400, 560)

	wantReady := i18n.T(i18n.LangEn, "audio.channel.ready_miremote")
	if !ttReady.HasText(wantReady) {
		t.Fatalf("expected ready caption %q, got %q", wantReady, ttReady.Texts())
	}
	if ttReady.HasText("Bluetooth Permission Needed") {
		t.Fatalf("did not expect Bluetooth warning when granted, got %q", ttReady.Texts())
	}
	if !ttReady.HasText("How to Pair Xiaomi Remote") || !ttReady.HasText("Open Bluetooth Settings") {
		t.Fatalf("expected pairing guide when disconnected and Bluetooth granted, got %q", ttReady.Texts())
	}

	// Switch to Permissions -> no denied permissions so reauthorize tip must stay hidden.
	if err := ttReady.Click("Permissions"); err != nil {
		t.Fatalf("Click Permissions: %v", err)
	}
	if ttReady.HasText("remove it, and drag XiaomiMic in again") {
		t.Fatalf("did not expect reauthorize tip when all granted, got %q", ttReady.Texts())
	}

	if u := ttReady.Untracked(); len(u) > 0 {
		t.Errorf("ready tester untracked reads: %v", u)
	}
	if ow := ttReady.OwnedWrites(); len(ow) > 0 {
		t.Errorf("ready tester owned writes: %v", ow)
	}
	if se := ttReady.StaticEffects(); len(se) > 0 {
		t.Errorf("ready tester static effects: %v", se)
	}

	// 2. Missing virtual channel + Bluetooth Denied -> banners, copy brew command, guiding state, and reauthorize tip.
	cfgPath2 := filepath.Join(t.TempDir(), "config2.json")
	permsMissing := &syncStubPerms{snap: permissions.Snapshot{
		Bluetooth:       permissions.StatusDenied,
		InputMonitoring: permissions.StatusNotDetermined,
		Accessibility:   permissions.StatusGranted,
		Microphone:      permissions.StatusGranted,
	}}
	guideStarted := make(chan permissions.Kind, 2)
	releaseGuide := make(chan struct{})

	ctrlMissing := core.NewControllerWithDeps(cfgPath2, core.Deps{
		BLE: &stubBLE{state: ble.DeviceState{Phase: ble.PhaseStopped, Power: ble.PowerOn}},
		Audio: &stubAudio{
			devices: []audio.DeviceInfo{
				{ID: 1, UID: "builtin-spk", Name: "MacBook Pro Speakers", OutputChannels: 2},
			},
			vol: 100,
		},
		HID:         &stubHID{},
		Input:       stubInjector{},
		Permissions: permsMissing,
		Startup:     stubStartup{state: startup.StateNotRegistered},
		GuidePermission: func(ctx context.Context, kind permissions.Kind, appName string) (permissions.Status, error) {
			guideStarted <- kind
			select {
			case <-releaseGuide:
				return permissions.StatusDenied, nil
			case <-ctx.Done():
				return permissions.StatusDenied, ctx.Err()
			}
		},
	})
	if err := ctrlMissing.Start(); err != nil {
		t.Fatalf("ctrlMissing.Start: %v", err)
	}
	defer func() { _ = ctrlMissing.Close() }()
	ctrlMissing.SetLanguage(i18n.LangEn)

	appMissing := NewAppUI(ctrlMissing)
	defer appMissing.Destroy()
	tt := ui.NewTester(appMissing.RenderPanel, 400, 560)

	if !tt.HasText("Bluetooth Permission Needed") || !tt.HasText("Grant Bluetooth Access") {
		t.Fatalf("expected Bluetooth inline prompt in Overview, got %q", tt.Texts())
	}
	if tt.HasText("How to Pair Xiaomi Remote") {
		t.Fatalf("did not expect pairing guide when Bluetooth is denied, got %q", tt.Texts())
	}
	if !tt.HasText("No Virtual Microphone Channel Found") || !tt.HasText("Copy Install Command (BlackHole 2ch)") {
		t.Fatalf("expected missing virtual channel box in Overview, got %q", tt.Texts())
	}

	// Click Copy Install Command -> copies brew command and shows notice.
	if err := tt.Click("Copy Install Command (BlackHole 2ch)"); err != nil {
		t.Fatalf("Click Copy Install Command: %v", err)
	}
	if got := tt.Clipboard(); got != "brew install blackhole-2ch" {
		t.Fatalf("Clipboard = %q, want brew install blackhole-2ch", got)
	}
	tt.Frame()
	if !tt.HasText("Copied: brew install blackhole-2ch") {
		t.Fatalf("expected copied notice banner, got %q", tt.Texts())
	}

	// Switch to Permissions tab -> verify role badges, Guide & Grant, reauthorize tip, and live guiding banner.
	if err := tt.Click("Permissions"); err != nil {
		t.Fatalf("Click Permissions: %v", err)
	}
	if !tt.HasText("Required") || !tt.HasText("Key Mapping") || !tt.HasText("Audio Test") {
		t.Fatalf("expected permission role badges, got %q", tt.Texts())
	}
	if !tt.HasText("Guide & Grant") {
		t.Fatalf("expected Guide & Grant button, got %q", tt.Texts())
	}
	tt.Scroll(ui.Point{X: 200, Y: 300}, 0, -800)
	if !tt.HasText("drag XiaomiMic in again") {
		t.Fatalf("expected reauthorize tip when permission is denied, got %q", tt.Texts())
	}
	tt.Scroll(ui.Point{X: 200, Y: 300}, 0, 800)

	// Start guiding Bluetooth -> UI updates to show live guiding banner + Cancel button.
	ctrlMissing.GuidePermission(permissions.KindBluetooth)
	select {
	case got := <-guideStarted:
		if got != permissions.KindBluetooth {
			t.Fatalf("guide started for %q, want bluetooth", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for GuidePermission")
	}
	tt.Frame()
	if !tt.HasText("Drag the floating card under System Settings") || !tt.HasText("Cancel") {
		t.Fatalf("expected live guiding banner, got %q", tt.Texts())
	}

	// Click Cancel -> cancels guide and restores Guide & Grant button.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Click Cancel: %v", err)
	}
	close(releaseGuide)
	tt.Frame()
	if !tt.HasText("Guide & Grant") {
		t.Fatalf("expected Guide & Grant restored after Cancel, got %q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("missing tester untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("missing tester owned writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("missing tester static effects: %v", se)
	}
}

func TestPairingGuideVisibilityAndBluetoothSettingsButton(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	btOpened := make(chan struct{}, 2)
	bleStub := &stubBLE{
		state: ble.DeviceState{
			Phase:      ble.PhaseStopped,
			Power:      ble.PowerOn,
			Model:      atvv.ModelUnknown,
			PowerState: atvv.PowerStateUnknown,
		},
	}
	ctrl := core.NewControllerWithDeps(cfgPath, core.Deps{
		BLE: bleStub,
		Audio: &stubAudio{
			devices: []audio.DeviceInfo{
				{ID: 1, UID: "MiRemoteV2ch_UID", Name: "MiRemoteV 2ch", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: audio.ChannelMiRemoteV2ch},
			},
			vol: 100,
		},
		HID:   &stubHID{},
		Input: stubInjector{},
		Permissions: &syncStubPerms{snap: permissions.Snapshot{
			Bluetooth:       permissions.StatusGranted,
			InputMonitoring: permissions.StatusGranted,
			Accessibility:   permissions.StatusGranted,
			Microphone:      permissions.StatusGranted,
		}},
		Startup: stubStartup{state: startup.StateNotRegistered},
		OpenBluetoothSettings: func() error {
			btOpened <- struct{}{}
			return nil
		},
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("ctrl.Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()
	ctrl.SetLanguage(i18n.LangEn)

	appUI := NewAppUI(ctrl)
	defer appUI.Destroy()
	tt := ui.NewTester(appUI.RenderPanel, 400, 560)

	// Disconnected + Bluetooth granted -> pairing guide visible and button works.
	if !tt.HasText("How to Pair Xiaomi Remote") ||
		!tt.HasText("Hold Home + Menu together to enter Bluetooth pairing mode") ||
		!tt.HasText("Open Bluetooth Settings") {
		t.Fatalf("expected pairing guide when disconnected, got %q", tt.Texts())
	}

	if err := tt.Click("Open Bluetooth Settings"); err != nil {
		t.Fatalf("Click Open Bluetooth Settings: %v", err)
	}
	select {
	case <-btOpened:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for OpenBluetoothSettings")
	}

	// Simulate remote connected -> pairing guide must hide cleanly.
	bleStub.cb.OnStateChange(ble.DeviceState{
		Connected:    true,
		Phase:        ble.PhaseReady,
		Power:        ble.PowerOn,
		PeripheralID: "uuid-rc003",
		Name:         "Xiaomi Bluetooth Remote 2 Pro",
		Model:        atvv.ModelRC003,
	})
	tt.Frame()

	if tt.HasText("How to Pair Xiaomi Remote") || tt.HasText("Open Bluetooth Settings") {
		t.Fatalf("expected pairing guide hidden once connected, got %q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

func assertCleanReactivity(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned signal writes: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects: %v", se)
	}
}

func waitUntilUI(t *testing.T, tt *ui.Tester, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if tt != nil {
			tt.Frame()
		}
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	if tt != nil {
		tt.Frame()
	}
	if !cond() {
		t.Fatalf("condition not satisfied within %v", timeout)
	}
}

type cancellableTestUpdater struct {
	mu             sync.Mutex
	curVer         string
	canSelf        bool
	rel            *updater.ReleaseInfo
	installStarted chan struct{}
	cancelled      bool
}

func (u *cancellableTestUpdater) CurrentVersion() string { return u.curVer }
func (u *cancellableTestUpdater) CanSelfUpdate() bool    { return u.canSelf }
func (u *cancellableTestUpdater) Check(context.Context) (*updater.ReleaseInfo, bool, error) {
	return u.rel, true, nil
}
func (u *cancellableTestUpdater) Install(ctx context.Context, _ updater.ReleaseInfo, onProgress func(downloaded, total int64)) error {
	if onProgress != nil {
		onProgress(2560*1024, 5120*1024)
	}
	select {
	case <-u.installStarted:
	default:
		close(u.installStarted)
	}
	<-ctx.Done()
	u.mu.Lock()
	u.cancelled = true
	u.mu.Unlock()
	return ctx.Err()
}

func TestKeysTabAppPickerLiveActivityAndCounts(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.Language = i18n.LangEn
	cfg.CustomMappingEnabled = true
	// Clear any long-press bindings so Long count is 0 while Single and Double > 0.
	for btn, perBtn := range cfg.ButtonBindings {
		delete(perBtn, config.TriggerLong)
		cfg.ButtonBindings[btn] = perBtn
	}
	cfg.ButtonBindings[string(keymap.ButtonOK)][config.TriggerSingle] = config.ButtonBinding{
		Action:  config.ActionOpenApp,
		AppPath: "/Applications/Safari.app",
	}
	cfg.ButtonBindings[string(keymap.ButtonMenu)][config.TriggerDouble] = config.ButtonBinding{
		Action: config.ActionPlayPause,
	}
	if err := config.SaveTo(cfgPath, cfg); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	hidStub := &stubHID{}
	ctrl := core.NewControllerWithDeps(cfgPath, core.Deps{
		BLE:   &stubBLE{state: ble.DeviceState{Phase: ble.PhaseStopped, Power: ble.PowerOn}},
		Audio: &stubAudio{vol: 100},
		HID:   hidStub,
		Input: stubInjector{},
		Permissions: &syncStubPerms{snap: permissions.Snapshot{
			Bluetooth:       permissions.StatusGranted,
			InputMonitoring: permissions.StatusGranted,
			Accessibility:   permissions.StatusGranted,
			Microphone:      permissions.StatusGranted,
		}},
		Startup: stubStartup{state: startup.StateNotRegistered},
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("ctrl.Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	// Hidden panel: emitting button activity before panel opens must be a safe no-op.
	appUI := NewAppUI(ctrl)
	defer appUI.Destroy()
	hidStub.emitReport([]uint16{keymap.ButtonOK.HIDUsage()})
	hidStub.emitReport(nil)
	if appUI.activeButton.Peek() != "" {
		t.Fatalf("expected activeButton to stay empty when panel is hidden, got %q", appUI.activeButton.Peek())
	}

	pickerCalled := make(chan string, 1)
	appUI.pickApp = func(title string) (string, error) {
		pickerCalled <- title
		return "/Applications/Calculator.app", nil
	}

	tt := ui.NewTester(appUI.RenderPanel, 400, 560)
	if err := tt.Click("Keys"); err != nil {
		t.Fatalf("Click Keys: %v", err)
	}

	// Verify configured trigger counts in Segmented labels.
	if !tt.HasText("Single Press (") || !tt.HasText("Double Press (") {
		t.Fatalf("expected trigger counts in segmented labels, got %q", tt.Texts())
	}
	if !tt.HasExactText("Long Press") {
		t.Fatalf("expected Long Press without count when 0, got %q", tt.Texts())
	}

	// Verify ActionOpenApp Choose… button calls pickApp and updates binding + notice.
	if err := tt.Click("Choose…"); err != nil {
		t.Fatalf("Click Choose…: %v", err)
	}
	select {
	case title := <-pickerCalled:
		if title == "" {
			t.Fatal("expected non-empty dialog title")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for pickApp")
	}
	waitUntilUI(t, tt, time.Second, func() bool {
		return ctrl.Snapshot().Config.ButtonBindings[string(keymap.ButtonOK)][config.TriggerSingle].AppPath == "/Applications/Calculator.app" &&
			tt.HasText("Bound to Calculator.app")
	})

	// Verify live button press highlight & trigger badge in Keys tab.
	// ButtonMenu has TriggerDouble configured, so initial press remains in "Pressed" state.
	hidStub.emitReport([]uint16{keymap.ButtonMenu.HIDUsage()})
	waitUntilUI(t, tt, time.Second, func() bool {
		return tt.HasExactText("Pressed")
	})
	hidStub.emitReport(nil)

	// ButtonOK has only TriggerSingle configured, so press immediately recognizes "Single".
	hidStub.emitReport([]uint16{keymap.ButtonOK.HIDUsage()})
	waitUntilUI(t, tt, time.Second, func() bool {
		return tt.HasExactText("Single")
	})
	hidStub.emitReport(nil)

	assertCleanReactivity(t, tt)
}

func TestOverviewClippingWarnAndVirtualDriverDownloadLinks(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	audioStub := &stubAudio{
		devices: []audio.DeviceInfo{
			{ID: 1, UID: "builtin-spk", Name: "MacBook Pro Speakers", OutputChannels: 2},
		},
		vol: 100,
	}
	openedCh := make(chan string, 4)
	ctrl := core.NewControllerWithDeps(cfgPath, core.Deps{
		BLE:   &stubBLE{state: ble.DeviceState{Phase: ble.PhaseStopped, Power: ble.PowerOn}},
		Audio: audioStub,
		HID:   &stubHID{},
		Input: stubInjector{},
		Permissions: &syncStubPerms{snap: permissions.Snapshot{
			Bluetooth:       permissions.StatusGranted,
			InputMonitoring: permissions.StatusGranted,
			Accessibility:   permissions.StatusGranted,
			Microphone:      permissions.StatusGranted,
		}},
		Startup: stubStartup{state: startup.StateNotRegistered},
		OpenURL: func(rawURL string) error {
			openedCh <- rawURL
			return nil
		},
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("ctrl.Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()
	ctrl.SetLanguage(i18n.LangEn)

	appUI := NewAppUI(ctrl)
	defer appUI.Destroy()
	tt := ui.NewTester(appUI.RenderPanel, 400, 560)

	// Direct virtual audio driver download buttons (scroll into view when pairing guide is above).
	tt.Scroll(ui.Point{X: 200, Y: 300}, 0, 250)
	if err := tt.Click("Download BlackHole 2ch"); err != nil {
		t.Fatalf("Click Download BlackHole 2ch: %v", err)
	}
	if err := tt.Click("Download MiRemoteV 2ch"); err != nil {
		t.Fatalf("Click Download MiRemoteV 2ch: %v", err)
	}
	var gotURLs []string
	for len(gotURLs) < 2 {
		select {
		case u := <-openedCh:
			gotURLs = append(gotURLs, u)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for OpenURL calls, got %v", gotURLs)
		}
	}
	if !((gotURLs[0] == "https://existential.audio/blackhole/" && gotURLs[1] == "https://github.com/HD838A/remote-mic-app/releases") ||
		(gotURLs[1] == "https://existential.audio/blackhole/" && gotURLs[0] == "https://github.com/HD838A/remote-mic-app/releases")) {
		t.Fatalf("unexpected OpenURL targets: %v", gotURLs)
	}

	// Clean audio -> no Clipping badge.
	if tt.HasExactText("Clipping") {
		t.Fatalf("did not expect Clipping warning initially, got %q", tt.Texts())
	}

	// Boost gain > 100% and emit clipping audio level -> Clipping badge appears.
	ctrl.SetVolumePercent(150)
	tt.Frame()
	audioStub.emitLevel(audio.LevelSnapshot{
		Active:        true,
		RMSdBFS:       -1.2,
		Normalized:    0.95,
		ClippingCount: 2,
	})
	waitUntilUI(t, tt, time.Second, func() bool {
		return tt.HasExactText("Clipping")
	})

	// Click 100% gain reset button -> Clipping badge clears promptly.
	if err := tt.Click("100%"); err != nil {
		t.Fatalf("Click 100%% reset gain: %v", err)
	}
	tt.Frame()
	if tt.HasExactText("Clipping") {
		t.Fatalf("expected Clipping warning cleared after resetting gain to 100%%, got %q", tt.Texts())
	}

	assertCleanReactivity(t, tt)
}

func TestSettingsUpdateProgressCancelHeaderBatteryAndTypedNotices(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	bat85 := 85
	bleStub := &stubBLE{
		state: ble.DeviceState{
			Connected:      true,
			Phase:          ble.PhaseReady,
			Power:          ble.PowerOn,
			Model:          atvv.ModelRC003,
			Name:           "Xiaomi Remote 2 Pro",
			BatteryPercent: &bat85,
		},
	}
	upd := &cancellableTestUpdater{
		curVer:  "0.1.1",
		canSelf: true,
		rel: &updater.ReleaseInfo{
			Version:   "0.2.0",
			TagName:   "v0.2.0",
			HTMLURL:   "https://github.com/HD838A/remote-mic-app/releases/tag/v0.2.0",
			AssetName: "XiaomiMic-0.2.0-darwin-arm64.zip",
			AssetURL:  "https://example.test/XiaomiMic-0.2.0.zip",
			AssetSize: 5120 * 1024,
		},
		installStarted: make(chan struct{}),
	}
	ctrl := core.NewControllerWithDeps(cfgPath, core.Deps{
		BLE: bleStub,
		Audio: &stubAudio{
			devices: []audio.DeviceInfo{
				{ID: 1, UID: "MiRemoteV2ch_UID", Name: "MiRemoteV 2ch", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: audio.ChannelMiRemoteV2ch},
			},
			vol: 100,
		},
		HID:   &stubHID{},
		Input: stubInjector{},
		Permissions: &syncStubPerms{snap: permissions.Snapshot{
			Bluetooth:       permissions.StatusGranted,
			InputMonitoring: permissions.StatusGranted,
			Accessibility:   permissions.StatusGranted,
			Microphone:      permissions.StatusGranted,
		}},
		Startup: stubStartup{state: startup.StateNotRegistered},
		Updater: upd,
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("ctrl.Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()
	ctrl.SetLanguage(i18n.LangEn)

	appUI := NewAppUI(ctrl)
	defer appUI.Destroy()
	tt := ui.NewTester(appUI.RenderPanel, 400, 560)

	// Header battery indicator visible when connected + MissingCount() == 0.
	if !tt.HasExactText("85%") {
		t.Fatalf("expected compact 85%% battery badge in header, got %q", tt.Texts())
	}

	// Typed notice banners: NoticeSuccess & NoticeError.
	ctrl.SetNoticeWithKind(core.NoticeSuccess, "Saved cleanly", 0)
	waitUntilUI(t, tt, time.Second, func() bool {
		return tt.HasText("Saved cleanly")
	})
	ctrl.SetNoticeWithKind(core.NoticeError, "Update check failed", 0)
	waitUntilUI(t, tt, time.Second, func() bool {
		return tt.HasText("Update check failed")
	})
	ctrl.ClearNotice()
	tt.Frame()

	// Switch to Settings tab and run update check -> downloading -> cancel.
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("Click Settings: %v", err)
	}
	ctrl.CheckForUpdates(false)
	waitUntilUI(t, tt, time.Second, func() bool {
		return tt.HasText("Update & Relaunch")
	})

	if err := tt.Click("Update & Relaunch"); err != nil {
		t.Fatalf("Click Update & Relaunch: %v", err)
	}
	select {
	case <-upd.installStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for update download to start")
	}

	waitUntilUI(t, tt, time.Second, func() bool {
		return tt.HasText("2.5 / 5.0 MB") && tt.HasExactText("Cancel")
	})

	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Click Cancel: %v", err)
	}
	waitUntilUI(t, tt, time.Second, func() bool {
		return ctrl.Snapshot().Update.Status == updater.StatusAvailable && tt.HasText("Update & Relaunch")
	})

	assertCleanReactivity(t, tt)
}

type stubDriverInstaller struct {
	mu        sync.Mutex
	info      audio.BundledDriverInfo
	onInstall func()
}

func (s *stubDriverInstaller) Detect() audio.BundledDriverInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

func (s *stubDriverInstaller) Install(_ context.Context, _, _ string) error {
	s.mu.Lock()
	s.info.InstalledOnDisk = true
	cb := s.onInstall
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

func (s *stubDriverInstaller) Uninstall(_ context.Context, _ string) error {
	s.mu.Lock()
	s.info.InstalledOnDisk = false
	s.mu.Unlock()
	return nil
}

func TestBundledVirtualDriverInstallButtonInOverviewAndSettings(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.Language = i18n.LangEn
	cfg.VirtualDriverAutoInstallDismissed = true // Test manual click path cleanly.
	if err := config.SaveTo(cfgPath, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	speakers := audio.DeviceInfo{ID: 1, UID: "BuiltInSpeaker", Name: "MacBook Pro Speakers", OutputChannels: 2}
	xiaomiMic := audio.DeviceInfo{
		ID: 99, UID: audio.XiaomiMicDriverUID, Name: audio.XiaomiMicDriverName,
		OutputChannels: 2, InputChannels: 2, TransportType: audio.TransportTypeUSB,
		IsVirtual: true, IsRecommended: true, ChannelKind: audio.ChannelXiaomiMic2ch,
	}
	au := &stubAudio{devices: []audio.DeviceInfo{speakers}}
	drv := &stubDriverInstaller{
		info: audio.BundledDriverInfo{
			BundledPath:      "/fake/XiaomiMicAudio.driver",
			BundledAvailable: true,
		},
		onInstall: func() {
			au.mu.Lock()
			au.devices = []audio.DeviceInfo{xiaomiMic, speakers}
			au.mu.Unlock()
		},
	}

	poll := 10 * time.Millisecond
	ctrl := core.NewControllerWithDeps(cfgPath, core.Deps{
		BLE:                &stubBLE{},
		Audio:              au,
		HID:                &stubHID{},
		Input:              &stubInjector{},
		Permissions:        &stubPerms{snap: permissions.Snapshot{Bluetooth: permissions.StatusGranted}},
		Startup:            &stubStartup{state: startup.StateNotRegistered},
		DriverInstaller:    drv,
		DriverPollInterval: &poll,
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	app := NewAppUI(ctrl)
	defer app.Destroy()

	tt := ui.NewTester(app.RenderPanel, 400, 620)

	// Overview should offer the 1-click built-in install button when BundledAvailable is true.
	if !tt.HasText("Install Built-in Virtual Mic") {
		t.Fatalf("expected built-in driver install button in Overview, got %q", tt.Texts())
	}
	if err := tt.Click("Install Built-in Virtual Mic"); err != nil {
		t.Fatalf("Click Install Built-in Virtual Mic: %v", err)
	}

	waitUntilUI(t, tt, 2*time.Second, func() bool {
		return ctrl.Snapshot().SelectedAudioUID == audio.XiaomiMicDriverUID &&
			tt.HasText("Built-in virtual mic XiaomiMic 2ch ready")
	})

	// Settings should show Uninstall button now that driver is installed.
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("Click Settings: %v", err)
	}
	if !tt.HasText("Built-in Virtual Mic (XiaomiMic 2ch)") || !tt.HasText("Uninstall") {
		t.Fatalf("expected Settings driver card with Uninstall button, got %q", tt.Texts())
	}

	assertCleanReactivity(t, tt)
}
