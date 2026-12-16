package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"xiaomi-mic/internal/atvv"
	"xiaomi-mic/internal/audio"
	"xiaomi-mic/internal/ble"
	"xiaomi-mic/internal/config"
	"xiaomi-mic/internal/hid"
	"xiaomi-mic/internal/i18n"
	"xiaomi-mic/internal/input"
	"xiaomi-mic/internal/keymap"
	"xiaomi-mic/internal/permissions"
	"xiaomi-mic/internal/startup"
	"xiaomi-mic/internal/updater"
)

const (
	voiceDrainTimeout          = 750 * time.Millisecond
	levelEmitMinSpacing        = 40 * time.Millisecond // ~25 Hz level updates
	closeWaitTimeout           = 500 * time.Millisecond
	audioRefreshDebounce       = 250 * time.Millisecond
	defaultResumeReconnectWait = 500 * time.Millisecond
	defaultAutoDriverDelay     = 1200 * time.Millisecond
	driverReloadPollInterval   = 250 * time.Millisecond
	driverReloadWaitTimeout    = 8 * time.Second
	feedbackNoticeDuration     = 4 * time.Second
)

// NoticeKind classifies transient notice banners shown in the UI.
type NoticeKind string

const (
	NoticeInfo    NoticeKind = "info"
	NoticeSuccess NoticeKind = "success"
	NoticeWarning NoticeKind = "warning"
	NoticeError   NoticeKind = "error"
)

// ButtonActivity describes a raw physical button press/release or recognized gesture trigger.
type ButtonActivity struct {
	Button  keymap.RemoteButton
	Trigger config.ButtonTrigger // empty when just raw press/release, or TriggerSingle/Double/Long when fired
	Pressed bool
	At      time.Time
}

// Snapshot is an immutable point-in-time view of all subsystem states.
type Snapshot struct {
	Config                 config.Config
	ResolvedLang           i18n.Lang
	Remote                 ble.DeviceState
	AudioDevices           []audio.DeviceInfo
	SelectedAudioUID       string
	HasVirtualAudioChannel bool
	VirtualChannelKind     audio.VirtualChannelKind
	PreferredVirtualName   string
	BundledDriver          audio.BundledDriverInfo
	DriverPhase            audio.DriverInstallPhase
	DriverError            string
	AudioLevel             audio.LevelSnapshot
	TestTonePlaying        bool
	HIDStatus              hid.Status
	Permissions            permissions.Snapshot
	GuidingPermission      *permissions.Kind
	StartupState           startup.State
	StartupError           string
	Update                 updater.State
	Notice                 string
	NoticeKind             NoticeKind
}

// Clone returns a deep copy of Snapshot safe for concurrent readers.
func (s Snapshot) Clone() Snapshot {
	out := s
	out.Config = cloneConfig(s.Config)
	out.Remote = s.Remote.Clone()
	out.Update = s.Update.Clone()
	if len(s.AudioDevices) > 0 {
		out.AudioDevices = make([]audio.DeviceInfo, len(s.AudioDevices))
		copy(out.AudioDevices, s.AudioDevices)
	}
	if s.GuidingPermission != nil {
		k := *s.GuidingPermission
		out.GuidingPermission = &k
	}
	return out
}

// BLEManager abstracts *ble.Manager for unit testing.
type BLEManager interface {
	UpdateCallbacks(cb ble.Callbacks)
	State() ble.DeviceState
	Start() error
	Stop()
	Close() error
	StartScan() error
	StopScan() error
	Connect(peripheralID string) error
	ReconnectNow() error
	Disconnect() error
	ForgetDevice() error
	RefreshBattery() error
	SetAutoReconnect(enabled bool)
	SetSavedPeripheral(id, name string, model atvv.RemoteModel)
}

// AudioBridge abstracts *audio.Bridge for unit testing.
type AudioBridge interface {
	ListDevices() ([]audio.DeviceInfo, error)
	SelectDevice(uid string) error
	SelectedDevice() *audio.DeviceInfo
	SetVolumePercent(percent int)
	VolumePercent() int
	SetLocalMonitor(enabled bool) error
	OnLevelChange(fn func(audio.LevelSnapshot))
	OnDevicesChange(fn func())
	BeginVoiceSession(gen uint64)
	EnqueueVoicePCM(gen uint64, samples []int16)
	EndVoiceSessionDrain(gen uint64, maxWait time.Duration)
	ForceStopVoiceSession(gen uint64)
	PlayTestTone() error
	StopTestTone()
	IsTestTonePlaying() bool
	Close() error
}

// HIDMonitor abstracts *hid.Monitor for unit testing.
type HIDMonitor interface {
	SetCallbacks(onReport func(usages []uint16), onStatus func(hid.Status))
	Start() error
	Stop()
	Close() error
	Status() hid.Status
	ApplyVoiceKeyMapping(mode config.VoiceKeyMode, fnTapMode bool, suppressPower bool) error
	RestoreVoiceKeyMapping() error
}

// InputInjector abstracts synthetic input dispatch for unit testing.
type InputInjector interface {
	Execute(binding config.ButtonBinding) error
	SendModifierState(keyCode uint16, flag uint64, down bool) error
	SendModifierTap(keyCode uint16, flag uint64) error
}

// PermissionsClient abstracts macOS TCC permission probing/requesting for unit testing.
type PermissionsClient interface {
	Probe() permissions.Snapshot
	Request(kind permissions.Kind) bool
	OpenSettings(kind permissions.Kind) error
}

// StartupClient abstracts macOS Login Item registration for unit testing.
type StartupClient interface {
	Status() startup.State
	SetEnabled(enabled bool) (startup.State, error)
	OpenLoginItemsSettings() error
}

// UpdaterClient abstracts GitHub Release update checking and installation for unit testing.
type UpdaterClient interface {
	CurrentVersion() string
	CanSelfUpdate() bool
	Check(ctx context.Context) (*updater.ReleaseInfo, bool, error)
	Install(ctx context.Context, rel updater.ReleaseInfo, onProgress func(downloaded, total int64)) error
}

// DriverInstallerClient abstracts bundled CoreAudio HAL driver detection and privileged install/uninstall.
type DriverInstallerClient interface {
	Detect() audio.BundledDriverInfo
	Install(ctx context.Context, bundledPath, prompt string) error
	Uninstall(ctx context.Context, prompt string) error
}

type noopDriverInstaller struct{}

func (noopDriverInstaller) Detect() audio.BundledDriverInfo                 { return audio.BundledDriverInfo{} }
func (noopDriverInstaller) Install(context.Context, string, string) error   { return audio.ErrBundledDriverMissing }
func (noopDriverInstaller) Uninstall(context.Context, string) error         { return nil }

// Deps supplies optional subsystem dependencies (primarily for testing).
type Deps struct {
	AppVersion             string
	BLE                    BLEManager
	Audio                  AudioBridge
	HID                    HIDMonitor
	Input                  InputInjector
	Permissions            PermissionsClient
	Startup                StartupClient
	Updater                UpdaterClient
	DriverInstaller        DriverInstallerClient
	GestureClock           keymap.Clock
	ResumeReconnectDelay   *time.Duration
	DriverAutoInstallDelay *time.Duration
	DriverPollInterval     *time.Duration
	Logger                 *log.Logger
	OnDockIconChange       func(show bool)
	OnRequestQuit          func()
	GuidePermission        func(ctx context.Context, kind permissions.Kind, appName string) (permissions.Status, error)
	RevealApp              func() error
	OpenBluetoothSettings  func() error
	OpenURL                func(rawURL string) error
	SnapshotSystemDefaults func() audio.DefaultSystemAudioDevices
	RestoreSystemDefaults  func(prev audio.DefaultSystemAudioDevices, driverUID string)
}

type realHIDMonitor struct {
	m *hid.Monitor
}

func (r *realHIDMonitor) SetCallbacks(onReport func(usages []uint16), onStatus func(hid.Status)) {
	r.m.OnReport = onReport
	r.m.OnStatusChange = onStatus
}

func (r *realHIDMonitor) Start() error              { return r.m.Start() }
func (r *realHIDMonitor) Stop()                     { r.m.Stop() }
func (r *realHIDMonitor) Close() error              { return r.m.Close() }
func (r *realHIDMonitor) Status() hid.Status        { return r.m.Status() }
func (r *realHIDMonitor) RestoreVoiceKeyMapping() error { return r.m.RestoreVoiceKeyMapping() }
func (r *realHIDMonitor) ApplyVoiceKeyMapping(mode config.VoiceKeyMode, fnTapMode bool, suppressPower bool) error {
	return r.m.ApplyVoiceKeyMapping(mode, fnTapMode, suppressPower)
}

type realInputInjector struct {
	inj *input.Injector
}

func (r *realInputInjector) Execute(binding config.ButtonBinding) error {
	return r.inj.Execute(binding)
}

func (r *realInputInjector) SendModifierState(keyCode uint16, flag uint64, down bool) error {
	return input.SendModifierState(keyCode, flag, down)
}

func (r *realInputInjector) SendModifierTap(keyCode uint16, flag uint64) error {
	return input.SendModifierTap(keyCode, flag)
}

type realPermissionsClient struct{}

func (realPermissionsClient) Probe() permissions.Snapshot        { return permissions.Probe() }
func (realPermissionsClient) Request(kind permissions.Kind) bool { return permissions.Request(kind) }
func (realPermissionsClient) OpenSettings(kind permissions.Kind) error {
	return permissions.OpenSettings(kind)
}

type realStartupClient struct{}

func (realStartupClient) Status() startup.State { return startup.Status() }
func (realStartupClient) SetEnabled(enabled bool) (startup.State, error) {
	return startup.SetEnabled(enabled)
}
func (realStartupClient) OpenLoginItemsSettings() error { return startup.OpenLoginItemsSettings() }

// Controller coordinates BLE, Audio, HID, Keymap, Input, Permissions, Startup, and Config.
type Controller struct {
	cfgPath string
	logger  *log.Logger

	ble     BLEManager
	audio   AudioBridge
	hid     HIDMonitor
	input   InputInjector
	perms   PermissionsClient
	startup StartupClient
	updater UpdaterClient
	driver  DriverInstallerClient
	gesture *keymap.GestureEngine

	onDockIconChange       func(show bool)
	onRequestQuit          func()
	guidePermission        func(ctx context.Context, kind permissions.Kind, appName string) (permissions.Status, error)
	revealApp              func() error
	openBluetoothSettings  func() error
	openURL                func(rawURL string) error
	snapshotSystemDefaults func() audio.DefaultSystemAudioDevices
	restoreSystemDefaults  func(prev audio.DefaultSystemAudioDevices, driverUID string)
	resumeReconnectDelay   time.Duration
	driverAutoInstallDelay time.Duration
	driverPollInterval     time.Duration

	mu                     sync.Mutex
	started                bool
	closed                 bool
	cfg                    config.Config
	cfgSnap                config.Config
	cfgLoadFailed          bool
	cfgDirty               bool
	remote                 ble.DeviceState
	audioDevices           []audio.DeviceInfo
	selectedAudioUID       string
	hasVirtualAudioChannel bool
	virtualChannelKind     audio.VirtualChannelKind
	preferredVirtualName   string
	bundledDriver          audio.BundledDriverInfo
	driverPhase            audio.DriverInstallPhase
	driverError            string
	driverCancel           context.CancelFunc
	autoDriverTimer        *time.Timer
	audioLevel             audio.LevelSnapshot
	testTonePlaying        bool
	hidStatus              hid.Status
	permSnap               permissions.Snapshot
	guidingPerm            *permissions.Kind
	guideCancel            context.CancelFunc
	guideGen               uint64
	startupState           startup.State
	startupError           string
	updateState            updater.State
	updateCancel           context.CancelFunc
	lastUpdateProgressEmit time.Time
	notice                 string
	noticeKind             NoticeKind
	noticeGen              uint64
	noticeTimer            *time.Timer

	voiceGen    uint64
	voiceActive bool
	modHeld     bool
	modCode     uint16
	modFlag     uint64

	lastLevelEmit  time.Time
	lastButtonMask atomic.Uint32

	// Lock-free hot-path caches (0 allocs, 0 mutex contention on Snapshot/AudioLevel/HID).
	snapCache         atomic.Pointer[Snapshot]
	snapDirty         atomic.Bool
	mappingActive     atomic.Bool
	bindingTable      atomic.Pointer[[keymap.ButtonCount][3]config.ButtonBinding]
	testToneAtom      atomic.Bool
	levelActiveAtom   atomic.Bool
	levelNormBits     atomic.Uint64
	levelRMSBits      atomic.Uint64
	levelPeakBits     atomic.Uint64
	levelClipsAtom    atomic.Uint64
	lastLevelEmitNano atomic.Int64

	subMu          sync.Mutex
	nextSubID      uint64
	subs           map[uint64]func(Snapshot)
	subsSnap       atomic.Pointer[[]func(Snapshot)]
	levelSubs      map[uint64]func(audio.LevelSnapshot)
	levelSubsSnap  atomic.Pointer[[]func(audio.LevelSnapshot)]
	buttonSubs     map[uint64]func(ButtonActivity)
	buttonSubsSnap atomic.Pointer[[]func(ButtonActivity)]

	actionCh       chan config.ButtonBinding
	voiceTapCh     chan string
	permReqCh      chan struct{}
	hidMapCh       chan struct{}
	audioRefreshCh chan struct{}
	stopCh         chan struct{}
	wg             sync.WaitGroup
}

// NewController creates a Controller backed by real macOS subsystems.
// If cfgPath is empty, config.DefaultPath() is used.
func NewController(cfgPath string) *Controller {
	return NewControllerWithDeps(cfgPath, Deps{})
}

// NewControllerWithDeps creates a Controller with injected dependencies for testing.
func NewControllerWithDeps(cfgPath string, deps Deps) *Controller {
	if cfgPath == "" {
		if p, err := config.DefaultPath(); err == nil {
			cfgPath = p
		}
	}
	logger := deps.Logger
	if logger == nil {
		logger = log.New(os.Stderr, "[xiaomi-mic] ", log.LstdFlags)
	}

	cfg := config.DefaultConfig()
	cfgLoadFailed := false
	if cfgPath != "" {
		if loaded, err := config.LoadFrom(cfgPath); err == nil {
			cfg = loaded
		} else {
			cfgLoadFailed = true
		}
	}

	bleMgr := deps.BLE
	if bleMgr == nil {
		var savedID, savedName string
		var savedModel atvv.RemoteModel
		if cfg.SavedRemote != nil {
			savedID = cfg.SavedRemote.PeripheralID
			savedName = cfg.SavedRemote.Name
			savedModel = atvv.RemoteModel(cfg.SavedRemote.Model)
		}
		bleMgr = ble.NewManager(ble.Options{
			Transport:         ble.NewDarwinTransport(),
			SavedPeripheralID: savedID,
			SavedName:         savedName,
			SavedModel:        savedModel,
			AutoReconnect:     cfg.AutoReconnect,
			Logger:            logger,
		}, ble.Callbacks{})
	}

	audioBr := deps.Audio
	if audioBr == nil {
		audioBr = audio.NewBridge()
	}

	hidMon := deps.HID
	if hidMon == nil {
		hidMon = &realHIDMonitor{m: hid.NewMonitor()}
	}

	inj := deps.Input
	if inj == nil {
		inj = &realInputInjector{inj: input.NewInjector()}
	}

	perms := deps.Permissions
	if perms == nil {
		perms = realPermissionsClient{}
	}

	st := deps.Startup
	if st == nil {
		st = realStartupClient{}
	}

	guideFn := deps.GuidePermission
	if guideFn == nil {
		guideFn = permissions.Guide
	}

	revealFn := deps.RevealApp
	if revealFn == nil {
		revealFn = permissions.RevealAppInFinder
	}

	openBTSettingsFn := deps.OpenBluetoothSettings
	if openBTSettingsFn == nil {
		openBTSettingsFn = permissions.OpenBluetoothSettings
	}

	upd := deps.Updater
	if upd == nil {
		upd = updater.New(updater.Options{
			CurrentVersion: deps.AppVersion,
		})
	}

	openURLFn := deps.OpenURL
	if openURLFn == nil {
		openURLFn = updater.OpenURL
	}

	resumeDelay := defaultResumeReconnectWait
	if deps.ResumeReconnectDelay != nil {
		resumeDelay = *deps.ResumeReconnectDelay
		if resumeDelay < 0 {
			resumeDelay = 0
		}
	}

	drv := deps.DriverInstaller
	if drv == nil {
		if deps.Audio != nil {
			// Injected fake audio bridge without explicit driver installer: stay hermetic in tests.
			drv = noopDriverInstaller{}
		} else {
			drv = audio.NewDriverInstaller()
		}
	}
	autoDriverDelay := defaultAutoDriverDelay
	if deps.DriverAutoInstallDelay != nil {
		autoDriverDelay = *deps.DriverAutoInstallDelay
		if autoDriverDelay < 0 {
			autoDriverDelay = 0
		}
	}
	driverPoll := driverReloadPollInterval
	if deps.DriverPollInterval != nil && *deps.DriverPollInterval > 0 {
		driverPoll = *deps.DriverPollInterval
	}

	snapSysDefFn := deps.SnapshotSystemDefaults
	restoreSysDefFn := deps.RestoreSystemDefaults
	if snapSysDefFn == nil || restoreSysDefFn == nil {
		if deps.Audio != nil {
			// Hermetic no-op defaults when Audio is injected in unit tests.
			if snapSysDefFn == nil {
				snapSysDefFn = func() audio.DefaultSystemAudioDevices { return audio.DefaultSystemAudioDevices{} }
			}
			if restoreSysDefFn == nil {
				restoreSysDefFn = func(audio.DefaultSystemAudioDevices, string) {}
			}
		} else {
			if snapSysDefFn == nil {
				snapSysDefFn = audio.GetDefaultSystemAudioDevices
			}
			if restoreSysDefFn == nil {
				restoreSysDefFn = audio.RestoreSystemAudioDefaultsIfHijacked
			}
		}
	}

	c := &Controller{
		cfgPath:                cfgPath,
		logger:                 logger,
		ble:                    bleMgr,
		audio:                  audioBr,
		hid:                    hidMon,
		input:                  inj,
		perms:                  perms,
		startup:                st,
		updater:                upd,
		driver:                 drv,
		onDockIconChange:       deps.OnDockIconChange,
		onRequestQuit:          deps.OnRequestQuit,
		guidePermission:        guideFn,
		revealApp:              revealFn,
		openBluetoothSettings:  openBTSettingsFn,
		openURL:                openURLFn,
		snapshotSystemDefaults: snapSysDefFn,
		restoreSystemDefaults:  restoreSysDefFn,
		resumeReconnectDelay:   resumeDelay,
		driverAutoInstallDelay: autoDriverDelay,
		driverPollInterval:     driverPoll,
		cfg:                    cfg,
		cfgSnap:                cloneConfig(cfg),
		cfgLoadFailed:          cfgLoadFailed,
		remote:                 bleMgr.State().Clone(),
		hidStatus:              hidMon.Status(),
		startupState:           startup.StateNotRegistered,
		bundledDriver:          drv.Detect(),
		driverPhase:            audio.DriverPhaseIdle,
		updateState: updater.State{
			Status:         updater.StatusIdle,
			CurrentVersion: upd.CurrentVersion(),
			CanSelfUpdate:  upd.CanSelfUpdate(),
		},
		subs:           make(map[uint64]func(Snapshot)),
		levelSubs:      make(map[uint64]func(audio.LevelSnapshot)),
		buttonSubs:     make(map[uint64]func(ButtonActivity)),
		actionCh:       make(chan config.ButtonBinding, 32),
		voiceTapCh:     make(chan string, 16),
		permReqCh:      make(chan struct{}, 1),
		hidMapCh:       make(chan struct{}, 1),
		audioRefreshCh: make(chan struct{}, 1),
		stopCh:         make(chan struct{}),
	}

	c.gesture = keymap.NewGestureEngine(
		keymap.GestureConfig{Clock: deps.GestureClock},
		cfg.ButtonBindings,
		c.handleGestureEvent,
	)

	c.rebuildBindingTableLocked()
	c.syncMappingActiveLocked()
	c.publishSnapshotLocked()
	c.wireCallbacks()
	return c
}

// SetOnDockIconChange registers a callback invoked when ShowDockIcon changes.
func (c *Controller) SetOnDockIconChange(fn func(show bool)) {
	c.mu.Lock()
	c.onDockIconChange = fn
	c.mu.Unlock()
}

func (c *Controller) wireCallbacks() {
	c.audio.OnLevelChange(c.handleAudioLevel)
	c.audio.OnDevicesChange(c.requestAudioRefresh)
	c.ble.UpdateCallbacks(ble.Callbacks{
		OnStateChange: c.handleBLEStateChange,
		OnVoiceStart:  c.handleVoiceStart,
		OnVoicePCM:    c.handleVoicePCM,
		OnVoiceStop:   c.handleVoiceStop,
	})
	c.hid.SetCallbacks(c.handleHIDReport, c.handleHIDStatusChange)
}

// Start loads configuration, probes permissions/startup/audio, and starts BLE & HID subsystems.
func (c *Controller) Start() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("core: controller is closed")
	}
	if c.started {
		c.mu.Unlock()
		return nil
	}
	c.started = true
	cfgPath := c.cfgPath
	c.mu.Unlock()

	cfg := config.DefaultConfig()
	cfgLoadFailed := false
	if cfgPath != "" {
		loaded, err := config.LoadFrom(cfgPath)
		if err != nil {
			c.logger.Printf("config load warning: %v", err)
			cfgLoadFailed = true
		}
		cfg = loaded
	}
	origLaunchAtLogin := cfg.LaunchAtLogin
	origSelectedAudioUID := cfg.SelectedAudioDeviceUID

	permSnap := c.perms.Probe()
	stState := c.startup.Status()
	if stState != startup.StateUnsupported && stState != startup.StateNotFound && !stState.NeedsApproval() {
		cfg.LaunchAtLogin = stState.IsEnabled()
	}

	devices, devErr := c.audio.ListDevices()
	if devErr != nil {
		c.logger.Printf("audio device list warning: %v", devErr)
	}
	selectedUID := pickAudioDeviceUID(cfg.SelectedAudioDeviceUID, devices)
	if selectedUID != "" {
		if err := c.audio.SelectDevice(selectedUID); err != nil {
			c.logger.Printf("audio device select warning: %v", err)
			selectedUID = ""
			if cur := c.audio.SelectedDevice(); cur != nil {
				selectedUID = cur.UID
			}
		} else {
			cfg.SelectedAudioDeviceUID = selectedUID
		}
	}
	c.audio.SetVolumePercent(cfg.OutputVolumePercent)
	if err := c.audio.SetLocalMonitor(cfg.LocalMonitorEnabled); err != nil {
		c.logger.Printf("audio local monitor warning: %v", err)
	}

	drvInfo := c.driver.Detect()

	c.mu.Lock()
	c.cfg = cfg
	c.cfgSnap = cloneConfig(cfg)
	c.cfgLoadFailed = cfgLoadFailed
	if !cfgLoadFailed && (cfg.LaunchAtLogin != origLaunchAtLogin || cfg.SelectedAudioDeviceUID != origSelectedAudioUID) {
		c.cfgDirty = true
	}
	c.permSnap = permSnap
	c.startupState = stState
	c.bundledDriver = drvInfo
	c.setAudioDevicesLocked(devices)
	c.selectedAudioUID = selectedUID
	shouldAutoInstallDriver := !c.hasVirtualAudioChannel && c.bundledDriver.BundledAvailable && !cfg.VirtualDriverAutoInstallDismissed
	autoDelay := c.driverAutoInstallDelay
	c.gesture.SetBindings(cfg.ButtonBindings)
	c.rebuildBindingTableLocked()
	c.syncMappingActiveLocked()
	c.publishSnapshotLocked()
	dockHook := c.onDockIconChange
	showDock := cfg.ShowDockIcon
	resolvedLang := i18n.Resolve(cfg.Language)
	c.mu.Unlock()

	permissions.SyncMygoLocale(resolvedLang)
	if dockHook != nil {
		dockHook(showDock)
	}

	if cfg.SavedRemote != nil {
		c.ble.SetSavedPeripheral(
			cfg.SavedRemote.PeripheralID,
			cfg.SavedRemote.Name,
			atvv.RemoteModel(cfg.SavedRemote.Model),
		)
	} else {
		c.ble.SetSavedPeripheral("", "", atvv.ModelUnknown)
	}
	c.ble.SetAutoReconnect(cfg.AutoReconnect)

	c.wg.Add(5)
	go c.actionWorker()
	go c.voiceTapWorker()
	go c.permWorker()
	go c.hidMapWorker()
	go c.audioRefreshWorker()

	if err := c.hid.Start(); err != nil {
		c.logger.Printf("hid monitor start warning: %v", err)
	}
	c.requestHIDMapApply()

	if cfg.AutoReconnect || cfg.SavedRemote != nil {
		if err := c.ble.Start(); err != nil {
			c.logger.Printf("ble manager start warning: %v", err)
			c.setNotice(err.Error())
		}
	} else {
		// Initialize transport/power state without aggressive auto-connect if user disabled AutoReconnect.
		if err := c.ble.Start(); err != nil {
			c.logger.Printf("ble manager start warning: %v", err)
			c.setNotice(err.Error())
		} else if !cfg.AutoReconnect && cfg.SavedRemote == nil {
			_ = c.ble.StopScan()
		}
	}

	c.emitSnapshot()

	if shouldAutoInstallDriver {
		c.mu.Lock()
		if !c.closed {
			c.autoDriverTimer = time.AfterFunc(autoDelay, func() {
				_ = c.startVirtualAudioDriverInstall(true)
			})
		}
		c.mu.Unlock()
	}
	return nil
}

// Close cleanly shuts down audio, restores hardware UserKeyMapping, stops HID/BLE, and saves config.
func (c *Controller) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.syncMappingActiveLocked()
	c.noticeGen++
	c.stopNoticeTimerLocked()
	c.voiceActive = false
	held := c.modHeld
	modCode := c.modCode
	modFlag := c.modFlag
	c.modHeld = false
	guideCancel := c.guideCancel
	c.guideCancel = nil
	c.guidingPerm = nil
	c.guideGen++
	updateCancel := c.updateCancel
	c.updateCancel = nil
	driverCancel := c.driverCancel
	c.driverCancel = nil
	if c.autoDriverTimer != nil {
		c.autoDriverTimer.Stop()
		c.autoDriverTimer = nil
	}
	cfgSnapshot := cloneConfig(c.cfg)
	cfgPath := c.cfgPath
	shouldSave := cfgPath != "" && !c.cfgLoadFailed && c.cfgDirty
	c.cfgDirty = false
	c.mu.Unlock()

	if guideCancel != nil {
		guideCancel()
	}
	if updateCancel != nil {
		updateCancel()
	}
	if driverCancel != nil {
		driverCancel()
	}
	close(c.stopCh)

	var saveErr error
	if shouldSave {
		saveErr = config.SaveTo(cfgPath, cfgSnapshot)
	}

	if held {
		_ = c.input.SendModifierState(modCode, modFlag, false)
	}

	c.gesture.Close()
	_ = c.hid.RestoreVoiceKeyMapping()
	c.hid.Stop()
	_ = c.hid.Close()
	_ = c.ble.Close()
	_ = c.audio.Close()

	waitDone := make(chan struct{})
	go func() {
		c.wg.Wait()
		close(waitDone)
	}()

	timer := time.NewTimer(closeWaitTimeout)
	defer timer.Stop()
	select {
	case <-waitDone:
	case <-timer.C:
		c.logger.Printf("controller close timed out waiting for background workers after %v", closeWaitTimeout)
	}

	return saveErr
}

// Snapshot returns an immutable point-in-time snapshot of the current controller state.
// Returned slices/maps are shared copy-on-write snapshots and must be treated as read-only;
// call Snapshot.Clone() if a mutable copy is required.
func (c *Controller) Snapshot() Snapshot {
	var snap Snapshot
	if !c.snapDirty.Load() {
		if ptr := c.snapCache.Load(); ptr != nil {
			snap = *ptr
			snap.AudioLevel = c.loadAudioLevel()
			return snap
		}
	}
	c.mu.Lock()
	snap = c.publishSnapshotLocked()
	c.mu.Unlock()
	snap.AudioLevel = c.loadAudioLevel()
	return snap
}

func (c *Controller) publishSnapshotLocked() Snapshot {
	snap := c.snapshotLocked()
	c.snapCache.Store(&snap)
	c.snapDirty.Store(false)
	return snap
}

func (c *Controller) loadAudioLevel() audio.LevelSnapshot {
	return audio.LevelSnapshot{
		RMSdBFS:       math.Float64frombits(c.levelRMSBits.Load()),
		PeakdBFS:      math.Float64frombits(c.levelPeakBits.Load()),
		Normalized:    math.Float64frombits(c.levelNormBits.Load()),
		ClippingCount: c.levelClipsAtom.Load(),
		Active:        c.levelActiveAtom.Load(),
	}
}

func (c *Controller) storeAudioLevel(lvl audio.LevelSnapshot) {
	c.levelRMSBits.Store(math.Float64bits(lvl.RMSdBFS))
	c.levelPeakBits.Store(math.Float64bits(lvl.PeakdBFS))
	c.levelNormBits.Store(math.Float64bits(lvl.Normalized))
	c.levelClipsAtom.Store(lvl.ClippingCount)
	c.levelActiveAtom.Store(lvl.Active)
}

func (c *Controller) syncMappingActiveLocked() {
	c.mappingActive.Store(!c.closed && c.cfg.CustomMappingEnabled && c.permSnap.CanMapButtons())
}

func triggerToSlot(tr config.ButtonTrigger) int {
	switch tr {
	case config.TriggerSingle:
		return 0
	case config.TriggerDouble:
		return 1
	case config.TriggerLong:
		return 2
	default:
		return -1
	}
}

func (c *Controller) rebuildBindingTableLocked() {
	var tbl [keymap.ButtonCount][3]config.ButtonBinding
	for i := 0; i < keymap.ButtonCount; i++ {
		btn := keymap.ButtonByIndex(i)
		if perBtn := c.cfg.ButtonBindings[string(btn)]; perBtn != nil {
			for tr, b := range perBtn {
				if slot := triggerToSlot(tr); slot >= 0 && b.Action != "" && b.Action != config.ActionDisabled {
					tbl[i][slot] = cloneBinding(b)
				}
			}
		}
	}
	c.bindingTable.Store(&tbl)
}

func (c *Controller) snapshotLocked() Snapshot {
	return Snapshot{
		Config:                 c.cfgSnap,
		ResolvedLang:           i18n.Resolve(c.cfg.Language),
		Remote:                 c.remote,
		AudioDevices:           c.audioDevices,
		SelectedAudioUID:       c.selectedAudioUID,
		HasVirtualAudioChannel: c.hasVirtualAudioChannel,
		VirtualChannelKind:     c.virtualChannelKind,
		PreferredVirtualName:   c.preferredVirtualName,
		BundledDriver:          c.bundledDriver,
		DriverPhase:            c.driverPhase,
		DriverError:            c.driverError,
		AudioLevel:             c.audioLevel,
		TestTonePlaying:        c.testTonePlaying,
		HIDStatus:              c.hidStatus,
		Permissions:            c.permSnap,
		GuidingPermission:      c.guidingPerm,
		StartupState:           c.startupState,
		StartupError:           c.startupError,
		Update:                 c.updateState.Clone(),
		Notice:                 c.notice,
		NoticeKind:             c.noticeKind,
	}
}

// Subscribe registers a listener invoked whenever state changes.
func (c *Controller) Subscribe(fn func(Snapshot)) (unsubscribe func()) {
	if fn == nil {
		return func() {}
	}
	c.subMu.Lock()
	c.nextSubID++
	id := c.nextSubID
	c.subs[id] = fn
	c.rebuildSubsSnapLocked()
	c.subMu.Unlock()

	return func() {
		c.subMu.Lock()
		delete(c.subs, id)
		c.rebuildSubsSnapLocked()
		c.subMu.Unlock()
	}
}

// SubscribeLevel registers a throttled (~25Hz) listener for real-time audio metering.
func (c *Controller) SubscribeLevel(fn func(audio.LevelSnapshot)) (unsubscribe func()) {
	if fn == nil {
		return func() {}
	}
	c.subMu.Lock()
	c.nextSubID++
	id := c.nextSubID
	c.levelSubs[id] = fn
	c.rebuildLevelSubsSnapLocked()
	c.subMu.Unlock()

	return func() {
		c.subMu.Lock()
		delete(c.levelSubs, id)
		c.rebuildLevelSubsSnapLocked()
		c.subMu.Unlock()
	}
}

// SubscribeButtonActivity registers a listener for live remote button press/release and gesture triggers.
func (c *Controller) SubscribeButtonActivity(fn func(ButtonActivity)) (unsubscribe func()) {
	if fn == nil {
		return func() {}
	}
	c.subMu.Lock()
	c.nextSubID++
	id := c.nextSubID
	c.buttonSubs[id] = fn
	c.rebuildButtonSubsSnapLocked()
	c.subMu.Unlock()

	return func() {
		c.subMu.Lock()
		delete(c.buttonSubs, id)
		c.rebuildButtonSubsSnapLocked()
		c.subMu.Unlock()
	}
}

func (c *Controller) rebuildSubsSnapLocked() {
	if len(c.subs) == 0 {
		c.subsSnap.Store(nil)
		return
	}
	s := make([]func(Snapshot), 0, len(c.subs))
	for _, fn := range c.subs {
		s = append(s, fn)
	}
	c.subsSnap.Store(&s)
}

func (c *Controller) rebuildLevelSubsSnapLocked() {
	if len(c.levelSubs) == 0 {
		c.levelSubsSnap.Store(nil)
		return
	}
	s := make([]func(audio.LevelSnapshot), 0, len(c.levelSubs))
	for _, fn := range c.levelSubs {
		s = append(s, fn)
	}
	c.levelSubsSnap.Store(&s)
}

func (c *Controller) rebuildButtonSubsSnapLocked() {
	if len(c.buttonSubs) == 0 {
		c.buttonSubsSnap.Store(nil)
		c.lastButtonMask.Store(0)
		return
	}
	s := make([]func(ButtonActivity), 0, len(c.buttonSubs))
	for _, fn := range c.buttonSubs {
		s = append(s, fn)
	}
	c.buttonSubsSnap.Store(&s)
}

func (c *Controller) emitSnapshot() {
	ptr := c.subsSnap.Load()
	if ptr == nil {
		return
	}
	listeners := *ptr
	snap := c.Snapshot()
	for _, fn := range listeners {
		fn(snap)
	}
}

func (c *Controller) emitLevel(lvl audio.LevelSnapshot) {
	ptr := c.levelSubsSnap.Load()
	if ptr == nil {
		return
	}
	for _, fn := range *ptr {
		fn(lvl)
	}
}

func (c *Controller) emitButtonActivity(act ButtonActivity) {
	ptr := c.buttonSubsSnap.Load()
	if ptr == nil {
		return
	}
	for _, fn := range *ptr {
		fn(act)
	}
}

// ClearNotice clears any transient notice banner.
func (c *Controller) ClearNotice() {
	c.mu.Lock()
	if c.notice == "" {
		c.clearNoticeLocked()
		c.mu.Unlock()
		return
	}
	c.clearNoticeLocked()
	c.mu.Unlock()
	c.emitSnapshot()
}

// SetNotice displays a transient info notice banner message in the UI.
func (c *Controller) SetNotice(msg string) {
	c.SetNoticeWithKind(NoticeInfo, msg, 0)
}

// SetNoticeWithKind displays a typed notice banner with optional auto-dismiss duration.
func (c *Controller) SetNoticeWithKind(kind NoticeKind, msg string, autoDismiss time.Duration) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.setNoticeLocked(kind, msg, autoDismiss)
	c.mu.Unlock()
	c.emitSnapshot()
}

func (c *Controller) setNotice(msg string) {
	c.SetNoticeWithKind(NoticeError, msg, 0)
}

func (c *Controller) stopNoticeTimerLocked() {
	if c.noticeTimer != nil {
		c.noticeTimer.Stop()
		c.noticeTimer = nil
	}
}

func (c *Controller) clearNoticeLocked() {
	c.noticeGen++
	c.stopNoticeTimerLocked()
	c.notice = ""
	c.noticeKind = ""
	c.snapDirty.Store(true)
}

func (c *Controller) setNoticeLocked(kind NoticeKind, msg string, autoDismiss time.Duration) {
	c.noticeGen++
	c.stopNoticeTimerLocked()
	c.snapDirty.Store(true)
	if msg == "" {
		c.notice = ""
		c.noticeKind = ""
		return
	}
	if kind == "" {
		kind = NoticeInfo
	}
	c.notice = msg
	c.noticeKind = kind
	if autoDismiss > 0 && !c.closed {
		gen := c.noticeGen
		c.noticeTimer = time.AfterFunc(autoDismiss, func() {
			c.mu.Lock()
			if c.closed || c.noticeGen != gen {
				c.mu.Unlock()
				return
			}
			c.notice = ""
			c.noticeKind = ""
			c.noticeTimer = nil
			c.snapDirty.Store(true)
			c.mu.Unlock()
			c.emitSnapshot()
		})
	}
}

// StartScan begins scanning for nearby Xiaomi BLE remotes.
func (c *Controller) StartScan() error {
	c.clearNoticeSilent()
	if err := c.ble.StartScan(); err != nil {
		c.setNotice(err.Error())
		return err
	}
	return nil
}

// StopScan stops an active BLE remote scan.
func (c *Controller) StopScan() error {
	err := c.ble.StopScan()
	if err != nil {
		c.setNotice(err.Error())
	}
	return err
}

// ConnectDevice connects to a discovered Xiaomi remote by peripheral ID.
func (c *Controller) ConnectDevice(peripheralID string) error {
	c.clearNoticeSilent()
	if err := c.ble.Connect(peripheralID); err != nil {
		c.setNotice(err.Error())
		return err
	}
	return nil
}

// ReconnectNow triggers an immediate BLE reconnect attempt.
func (c *Controller) ReconnectNow() error {
	c.clearNoticeSilent()
	if err := c.ble.ReconnectNow(); err != nil {
		c.setNotice(err.Error())
		return err
	}
	return nil
}

// Disconnect disconnects the currently connected remote without auto-reconnect.
func (c *Controller) Disconnect() error {
	c.clearNoticeSilent()
	if err := c.ble.Disconnect(); err != nil {
		c.setNotice(err.Error())
		return err
	}
	return nil
}

// ForgetRemote forgets the saved remote identity, disconnects, and persists config.
func (c *Controller) ForgetRemote() error {
	if err := c.ble.ForgetDevice(); err != nil {
		c.setNotice(err.Error())
		return err
	}

	c.mu.Lock()
	c.cfg.SavedRemote = nil
	lang := i18n.Resolve(c.cfg.Language)
	c.setNoticeLocked(NoticeSuccess, i18n.T(lang, "settings.forget_remote_done"), feedbackNoticeDuration)
	c.saveConfigLocked()
	c.mu.Unlock()

	c.emitSnapshot()
	return nil
}

// RefreshBattery triggers an immediate battery characteristic read on the connected remote.
func (c *Controller) RefreshBattery() error {
	err := c.ble.RefreshBattery()
	if err != nil {
		c.setNotice(err.Error())
	}
	return err
}

// RefreshAudioDevices re-enumerates output devices and selects a valid device if needed.
func (c *Controller) RefreshAudioDevices() error {
	devices, err := c.audio.ListDevices()
	if err != nil {
		c.setNotice(err.Error())
		return err
	}

	curSelected := c.audio.SelectedDevice()
	drvInfo := c.driver.Detect()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	prevHasVirtual := c.hasVirtualAudioChannel
	c.bundledDriver = drvInfo
	c.setAudioDevicesLocked(devices)
	nowHasVirtual := c.hasVirtualAudioChannel
	curUID := c.selectedAudioUID
	if curUID == "" {
		curUID = c.cfg.SelectedAudioDeviceUID
	}
	targetUID := pickAudioDeviceUID(curUID, devices)
	if !prevHasVirtual && nowHasVirtual {
		if curDev, ok := findDeviceByUID(devices, curUID); !ok || !curDev.IsVirtual {
			if pref := audio.FindPreferredVirtualDevice(devices); pref != nil {
				targetUID = pref.UID
			}
		}
	}
	needSelect := targetUID != "" && (targetUID != curUID || curSelected == nil || curSelected.UID != targetUID)
	c.mu.Unlock()

	if needSelect {
		if err := c.audio.SelectDevice(targetUID); err != nil {
			c.logger.Printf("audio select on refresh warning: %v", err)
		} else {
			c.mu.Lock()
			c.selectedAudioUID = targetUID
			c.cfg.SelectedAudioDeviceUID = targetUID
			c.saveConfigLocked()
			c.mu.Unlock()
		}
	} else {
		c.mu.Lock()
		if !containsDeviceUID(devices, c.selectedAudioUID) {
			c.selectedAudioUID = targetUID
		}
		c.mu.Unlock()
	}

	c.emitSnapshot()
	return nil
}

// SelectAudioDevice binds audio output to uid and persists the selection.
func (c *Controller) SelectAudioDevice(uid string) error {
	if err := c.audio.SelectDevice(uid); err != nil {
		c.setNotice(err.Error())
		return err
	}

	c.mu.Lock()
	c.selectedAudioUID = uid
	c.cfg.SelectedAudioDeviceUID = uid
	c.clearNoticeLocked()
	c.saveConfigLocked()
	c.snapDirty.Store(true)
	c.mu.Unlock()

	c.emitSnapshot()
	return nil
}

// InstallVirtualAudioDriver installs the bundled XiaomiMicAudio.driver via macOS privilege
// elevation, reloads coreaudiod, and automatically selects XiaomiMic 2ch once available.
func (c *Controller) InstallVirtualAudioDriver() error {
	return c.startVirtualAudioDriverInstall(false)
}

func (c *Controller) startVirtualAudioDriverInstall(auto bool) error {
	drvInfo := c.driver.Detect()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("core: controller is closed")
	}
	c.bundledDriver.BundledPath = drvInfo.BundledPath
	c.bundledDriver.InstalledPath = drvInfo.InstalledPath
	c.bundledDriver.BundledAvailable = drvInfo.BundledAvailable
	c.bundledDriver.InstalledOnDisk = drvInfo.InstalledOnDisk

	if auto && (c.hasVirtualAudioChannel || c.cfg.VirtualDriverAutoInstallDismissed) {
		c.mu.Unlock()
		return nil
	}
	if !drvInfo.BundledAvailable {
		c.mu.Unlock()
		if !auto {
			c.setNotice(audio.ErrBundledDriverMissing.Error())
		}
		return audio.ErrBundledDriverMissing
	}
	if c.driverPhase == audio.DriverPhaseInstalling || c.driverPhase == audio.DriverPhaseUninstalling {
		c.mu.Unlock()
		return nil
	}
	if c.autoDriverTimer != nil {
		c.autoDriverTimer.Stop()
		c.autoDriverTimer = nil
	}
	if !auto && c.cfg.VirtualDriverAutoInstallDismissed {
		c.cfg.VirtualDriverAutoInstallDismissed = false
		c.saveConfigLocked()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	c.driverCancel = cancel
	c.driverPhase = audio.DriverPhaseInstalling
	c.driverError = ""
	c.snapDirty.Store(true)
	lang := i18n.Resolve(c.cfg.Language)
	bundledPath := drvInfo.BundledPath
	pollInterval := c.driverPollInterval
	c.mu.Unlock()

	c.emitSnapshot()

	prompt := i18n.T(lang, "audio.driver.install_prompt")
	prevDefaults := c.snapshotSystemDefaults()
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer cancel()

		err := c.driver.Install(ctx, bundledPath, prompt)
		if err != nil {
			c.mu.Lock()
			c.driverCancel = nil
			if c.closed {
				c.mu.Unlock()
				return
			}
			if errors.Is(err, audio.ErrDriverInstallCanceled) {
				c.driverPhase = audio.DriverPhaseIdle
				c.driverError = ""
				if auto && !c.cfg.VirtualDriverAutoInstallDismissed {
					c.cfg.VirtualDriverAutoInstallDismissed = true
					c.saveConfigLocked()
				}
				c.snapDirty.Store(true)
				c.mu.Unlock()
				c.emitSnapshot()
				return
			}
			c.driverPhase = audio.DriverPhaseError
			c.driverError = err.Error()
			c.setNoticeLocked(NoticeError, i18n.Tf(i18n.Resolve(c.cfg.Language), "audio.driver.install_failed", err.Error()), 0)
			c.snapDirty.Store(true)
			c.mu.Unlock()
			c.emitSnapshot()
			return
		}

		// Wait for coreaudiod to finish reloading and expose XiaomiMic 2ch.
		foundUID := c.waitForXiaomiMicAudioDevice(ctx, pollInterval, true)
		// Immediately restore macOS system default input/output/system-output if CoreAudio
		// auto-switched them to the newly loaded USB-transport virtual driver.
		c.restoreSystemDefaults(prevDefaults, audio.XiaomiMicDriverUID)
		_ = c.RefreshAudioDevices()
		if foundUID != "" {
			// Only switch XiaomiMic.app's own output device, never macOS system defaults.
			_ = c.SelectAudioDevice(foundUID)
		}
		// Second safety pass after macOS default-device arbitration settles.
		c.restoreSystemDefaults(prevDefaults, audio.XiaomiMicDriverUID)

		afterInfo := c.driver.Detect()
		c.mu.Lock()
		c.driverCancel = nil
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.bundledDriver.BundledPath = afterInfo.BundledPath
		c.bundledDriver.InstalledPath = afterInfo.InstalledPath
		c.bundledDriver.BundledAvailable = afterInfo.BundledAvailable
		c.bundledDriver.InstalledOnDisk = afterInfo.InstalledOnDisk
		c.driverPhase = audio.DriverPhaseInstalled
		c.driverError = ""
		resolvedLang := i18n.Resolve(c.cfg.Language)
		if foundUID != "" {
			c.setNoticeLocked(NoticeSuccess, i18n.T(resolvedLang, "audio.driver.install_done_active"), feedbackNoticeDuration)
		} else {
			c.setNoticeLocked(NoticeSuccess, i18n.T(resolvedLang, "audio.driver.install_done_reload"), feedbackNoticeDuration)
		}
		c.snapDirty.Store(true)
		c.mu.Unlock()
		c.emitSnapshot()
	}()
	return nil
}

// UninstallVirtualAudioDriver removes the bundled XiaomiMicAudio.driver from /Library/Audio/Plug-Ins/HAL
// and reloads coreaudiod so audio routing falls back cleanly.
func (c *Controller) UninstallVirtualAudioDriver() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("core: controller is closed")
	}
	if c.driverPhase == audio.DriverPhaseInstalling || c.driverPhase == audio.DriverPhaseUninstalling {
		c.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	c.driverCancel = cancel
	c.driverPhase = audio.DriverPhaseUninstalling
	c.driverError = ""
	c.snapDirty.Store(true)
	lang := i18n.Resolve(c.cfg.Language)
	pollInterval := c.driverPollInterval
	c.mu.Unlock()

	c.emitSnapshot()

	prompt := i18n.T(lang, "audio.driver.uninstall_prompt")
	prevDefaults := c.snapshotSystemDefaults()
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer cancel()

		err := c.driver.Uninstall(ctx, prompt)
		if err != nil {
			c.mu.Lock()
			c.driverCancel = nil
			if c.closed {
				c.mu.Unlock()
				return
			}
			if errors.Is(err, audio.ErrDriverInstallCanceled) {
				c.driverPhase = audio.DriverPhaseIdle
				c.driverError = ""
				c.snapDirty.Store(true)
				c.mu.Unlock()
				c.emitSnapshot()
				return
			}
			c.driverPhase = audio.DriverPhaseError
			c.driverError = err.Error()
			c.setNoticeLocked(NoticeError, i18n.Tf(i18n.Resolve(c.cfg.Language), "audio.driver.uninstall_failed", err.Error()), 0)
			c.snapDirty.Store(true)
			c.mu.Unlock()
			c.emitSnapshot()
			return
		}

		c.waitForXiaomiMicAudioDevice(ctx, pollInterval, false)
		c.restoreSystemDefaults(prevDefaults, audio.XiaomiMicDriverUID)
		_ = c.RefreshAudioDevices()

		afterInfo := c.driver.Detect()
		c.mu.Lock()
		c.driverCancel = nil
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.bundledDriver.BundledPath = afterInfo.BundledPath
		c.bundledDriver.InstalledPath = afterInfo.InstalledPath
		c.bundledDriver.BundledAvailable = afterInfo.BundledAvailable
		c.bundledDriver.InstalledOnDisk = afterInfo.InstalledOnDisk
		c.driverPhase = audio.DriverPhaseIdle
		c.driverError = ""
		c.cfg.VirtualDriverAutoInstallDismissed = true
		c.saveConfigLocked()
		c.setNoticeLocked(NoticeSuccess, i18n.T(i18n.Resolve(c.cfg.Language), "audio.driver.uninstall_done"), feedbackNoticeDuration)
		c.snapDirty.Store(true)
		c.mu.Unlock()
		c.emitSnapshot()
	}()
	return nil
}

func (c *Controller) waitForXiaomiMicAudioDevice(ctx context.Context, pollInterval time.Duration, wantPresent bool) string {
	if pollInterval <= 0 {
		pollInterval = driverReloadPollInterval
	}
	deadline := time.NewTimer(driverReloadWaitTimeout)
	defer deadline.Stop()

	check := func() (string, bool) {
		devices, err := c.audio.ListDevices()
		if err != nil {
			return "", false
		}
		for _, d := range devices {
			if d.ChannelKind == audio.ChannelXiaomiMic2ch || strings.EqualFold(d.UID, audio.XiaomiMicDriverUID) {
				return d.UID, true
			}
		}
		return "", false
	}

	if uid, present := check(); present == wantPresent {
		return uid
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ""
		case <-c.stopCh:
			return ""
		case <-deadline.C:
			uid, _ := check()
			return uid
		case <-ticker.C:
			if uid, present := check(); present == wantPresent {
				return uid
			}
		}
	}
}

// SetVolumePercent updates output gain [0, 1000] and persists config.
func (c *Controller) SetVolumePercent(percent int) {
	clamped := audio.ClampVolumePercent(percent)
	c.audio.SetVolumePercent(clamped)

	c.mu.Lock()
	c.cfg.OutputVolumePercent = clamped
	c.saveConfigLocked()
	c.mu.Unlock()

	c.emitSnapshot()
}

// SetLocalMonitor enables or disables local speaker monitoring and persists config.
func (c *Controller) SetLocalMonitor(enabled bool) error {
	if err := c.audio.SetLocalMonitor(enabled); err != nil {
		c.setNotice(err.Error())
		return err
	}

	c.mu.Lock()
	c.cfg.LocalMonitorEnabled = enabled
	c.clearNoticeLocked()
	c.saveConfigLocked()
	c.mu.Unlock()

	c.emitSnapshot()
	return nil
}

// ToggleTestTone plays or stops the 440Hz audio test tone.
func (c *Controller) ToggleTestTone() error {
	if c.audio.IsTestTonePlaying() {
		c.audio.StopTestTone()
		c.mu.Lock()
		c.testTonePlaying = false
		c.testToneAtom.Store(false)
		c.clearNoticeLocked()
		c.snapDirty.Store(true)
		c.mu.Unlock()
		c.emitSnapshot()
		return nil
	}

	if err := c.audio.PlayTestTone(); err != nil {
		c.setNotice(err.Error())
		return err
	}
	c.mu.Lock()
	c.testTonePlaying = true
	c.testToneAtom.Store(true)
	c.clearNoticeLocked()
	c.snapDirty.Store(true)
	c.mu.Unlock()
	c.emitSnapshot()
	return nil
}

// SetVoiceKeyMode updates the macOS voice trigger key mode and reapplies hardware key mapping.
func (c *Controller) SetVoiceKeyMode(mode config.VoiceKeyMode) error {
	c.mu.Lock()
	c.cfg.VoiceKeyMode = mode
	c.cfg.Clamp()
	c.clearNoticeLocked()
	c.saveConfigLocked()
	c.mu.Unlock()

	err := c.applyVoiceKeyMapping()
	c.emitSnapshot()
	return err
}

// SetVoiceFnTapMode updates Fn Tap Mode (Typeless) and reapplies hardware key mapping.
func (c *Controller) SetVoiceFnTapMode(enabled bool) error {
	c.mu.Lock()
	c.cfg.VoiceFnTapMode = enabled
	c.clearNoticeLocked()
	c.saveConfigLocked()
	c.mu.Unlock()

	err := c.applyVoiceKeyMapping()
	c.emitSnapshot()
	return err
}

// SetCustomMappingEnabled toggles custom remote button mapping and persists config.
func (c *Controller) SetCustomMappingEnabled(enabled bool) {
	c.mu.Lock()
	c.cfg.CustomMappingEnabled = enabled
	c.syncMappingActiveLocked()
	c.clearNoticeLocked()
	c.saveConfigLocked()
	c.mu.Unlock()

	if !enabled {
		c.lastButtonMask.Store(0)
		c.gesture.Reset()
	}
	_ = c.applyVoiceKeyMapping()
	c.emitSnapshot()
}

// SetButtonBinding updates a single remote button trigger binding and persists config.
func (c *Controller) SetButtonBinding(button string, trigger config.ButtonTrigger, binding config.ButtonBinding) {
	c.mu.Lock()
	if c.cfg.ButtonBindings == nil {
		c.cfg.ButtonBindings = make(map[string]map[config.ButtonTrigger]config.ButtonBinding)
	}
	perBtn := c.cfg.ButtonBindings[button]
	if perBtn == nil {
		perBtn = make(map[config.ButtonTrigger]config.ButtonBinding)
		c.cfg.ButtonBindings[button] = perBtn
	}
	if binding.Action == "" || binding.Action == config.ActionDisabled {
		delete(perBtn, trigger)
		if trigger == config.TriggerSingle {
			perBtn[trigger] = config.ButtonBinding{Action: config.ActionDisabled}
		}
	} else {
		perBtn[trigger] = cloneBinding(binding)
	}
	bindingsCopy := cloneBindings(c.cfg.ButtonBindings)
	c.rebuildBindingTableLocked()
	c.clearNoticeLocked()
	c.saveConfigLocked()
	c.mu.Unlock()

	c.gesture.SetBindings(bindingsCopy)
	c.emitSnapshot()
}

// ResetKeyBindings restores all remote button mappings to factory defaults.
func (c *Controller) ResetKeyBindings() {
	c.mu.Lock()
	c.cfg.ResetBindings()
	bindingsCopy := cloneBindings(c.cfg.ButtonBindings)
	c.rebuildBindingTableLocked()
	c.clearNoticeLocked()
	c.saveConfigLocked()
	c.mu.Unlock()

	c.lastButtonMask.Store(0)
	c.gesture.Reset()
	c.gesture.SetBindings(bindingsCopy)
	c.emitSnapshot()
}

// RefreshPermissions triggers a synchronous permission probe and notifies subscribers.
func (c *Controller) RefreshPermissions() permissions.Snapshot {
	snap := c.perms.Probe()
	c.mu.Lock()
	closed := c.closed
	if !closed {
		c.permSnap = snap
		c.syncMappingActiveLocked()
		c.snapDirty.Store(true)
	}
	c.mu.Unlock()
	if !closed {
		c.emitSnapshot()
	}
	return snap
}

// RequestRefreshPermissions queues an asynchronous non-blocking permission refresh.
func (c *Controller) RequestRefreshPermissions() {
	select {
	case c.permReqCh <- struct{}{}:
	default:
	}
}

// RequestPermission prompts macOS for the specified permission and refreshes permission state.
func (c *Controller) RequestPermission(kind permissions.Kind) bool {
	ok := c.perms.Request(kind)
	c.RefreshPermissions()
	return ok
}

// OpenPermissionSettings opens System Settings to the privacy pane for kind.
func (c *Controller) OpenPermissionSettings(kind permissions.Kind) error {
	err := c.perms.OpenSettings(kind)
	if err != nil {
		c.setNotice(err.Error())
	}
	return err
}

// OpenBluetoothSettings opens macOS System Settings -> Bluetooth for pairing remotes.
func (c *Controller) OpenBluetoothSettings() error {
	err := c.openBluetoothSettings()
	if err != nil {
		c.setNotice(err.Error())
	}
	return err
}

// GuidePermission starts an interactive macOS authorization guide for kind.
// Only one guide runs at a time; starting a new one cancels any active guide.
func (c *Controller) GuidePermission(kind permissions.Kind) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	prevCancel := c.guideCancel
	c.guideGen++
	gen := c.guideGen
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	c.guideCancel = cancel
	k := kind
	c.guidingPerm = &k
	c.clearNoticeLocked()
	c.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}

	c.emitSnapshot()

	// Never add GuidePermission to c.wg: permissionflow.Guide's deferred teardown
	// calls mygo.RunOnMain synchronously, which would deadlock if Close() runs on
	// the macOS main thread (e.g., OnWillQuit during "Quit & Reopen") and waits on c.wg.
	go func() {
		defer cancel()

		c.mu.Lock()
		closedAtStart := c.closed
		c.mu.Unlock()
		if closedAtStart {
			return
		}

		tickerDone := make(chan struct{})
		var tickerWg sync.WaitGroup
		tickerWg.Add(1)
		go func() {
			defer tickerWg.Done()
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-c.stopCh:
					return
				case <-tickerDone:
					return
				case <-ticker.C:
					c.mu.Lock()
					closed := c.closed
					c.mu.Unlock()
					if closed {
						return
					}
					c.RefreshPermissions()
				}
			}
		}()

		_, err := c.guidePermission(ctx, kind, "XiaomiMic")
		close(tickerDone)
		tickerWg.Wait()

		c.mu.Lock()
		closed := c.closed
		isCurrent := !closed && c.guideGen == gen
		if isCurrent {
			c.guidingPerm = nil
			c.guideCancel = nil
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				c.setNoticeLocked(NoticeError, err.Error(), 0)
			}
			c.snapDirty.Store(true)
		}
		autoReconn := c.cfg.AutoReconnect
		remoteConnected := c.remote.Connected
		customMap := c.cfg.CustomMappingEnabled
		c.mu.Unlock()

		if closed {
			return
		}

		snap := c.RefreshPermissions()
		if snap.StatusFor(kind) == permissions.StatusGranted {
			switch kind {
			case permissions.KindBluetooth:
				if autoReconn || !remoteConnected {
					_ = c.ble.ReconnectNow()
				}
			case permissions.KindInputMonitoring, permissions.KindAccessibility:
				if customMap {
					c.requestHIDMapApply()
				}
			}
		}
	}()
}

// CancelPermissionGuide cancels any active permission authorization guide.
func (c *Controller) CancelPermissionGuide() {
	c.mu.Lock()
	cancel := c.guideCancel
	hadGuide := cancel != nil || c.guidingPerm != nil
	c.guideCancel = nil
	c.guidingPerm = nil
	c.guideGen++
	if hadGuide {
		c.snapDirty.Store(true)
	}
	closed := c.closed
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if hadGuide && !closed {
		c.emitSnapshot()
	}
}

// RevealAppInFinder reveals the current XiaomiMic app bundle or binary in Finder.
func (c *Controller) RevealAppInFinder() error {
	err := c.revealApp()
	if err != nil {
		c.setNotice(err.Error())
	}
	return err
}

// SetLanguage updates the UI language preference and persists config.
func (c *Controller) SetLanguage(lang i18n.Lang) {
	c.mu.Lock()
	c.cfg.Language = lang
	c.cfg.Clamp()
	c.clearNoticeLocked()
	c.saveConfigLocked()
	resolved := i18n.Resolve(c.cfg.Language)
	c.mu.Unlock()

	permissions.SyncMygoLocale(resolved)
	c.emitSnapshot()
}

// SetLaunchAtLogin registers or unregisters the macOS Login Item and persists config.
func (c *Controller) SetLaunchAtLogin(enabled bool) error {
	st, err := c.startup.SetEnabled(enabled)
	c.mu.Lock()
	c.startupState = st
	if err != nil {
		c.startupError = err.Error()
		c.setNoticeLocked(NoticeError, err.Error(), 0)
		// Keep requested preference synced if unbundled or requires approval.
		c.cfg.LaunchAtLogin = enabled
	} else {
		c.startupError = ""
		c.clearNoticeLocked()
		c.cfg.LaunchAtLogin = st.IsEnabled() || (enabled && st.NeedsApproval())
	}
	c.saveConfigLocked()
	c.mu.Unlock()

	c.emitSnapshot()
	return err
}

// OpenLoginItemsSettings opens macOS System Settings -> Login Items.
func (c *Controller) OpenLoginItemsSettings() error {
	err := c.startup.OpenLoginItemsSettings()
	if err != nil {
		c.setNotice(err.Error())
	}
	return err
}

// SetShowDockIcon toggles Dock icon visibility and notifies the UI activation-policy hook.
func (c *Controller) SetShowDockIcon(show bool) {
	c.mu.Lock()
	c.cfg.ShowDockIcon = show
	c.clearNoticeLocked()
	c.saveConfigLocked()
	hook := c.onDockIconChange
	c.mu.Unlock()

	if hook != nil {
		hook(show)
	}
	c.emitSnapshot()
}

// SetOpenPanelAtLaunch toggles opening the menubar panel on startup.
func (c *Controller) SetOpenPanelAtLaunch(open bool) {
	c.mu.Lock()
	c.cfg.OpenPanelAtLaunch = open
	c.clearNoticeLocked()
	c.saveConfigLocked()
	c.mu.Unlock()
	c.emitSnapshot()
}

// SetAutoReconnect toggles automatic BLE reconnection with backoff.
func (c *Controller) SetAutoReconnect(auto bool) {
	c.ble.SetAutoReconnect(auto)
	c.mu.Lock()
	c.cfg.AutoReconnect = auto
	c.clearNoticeLocked()
	c.saveConfigLocked()
	c.mu.Unlock()
	c.emitSnapshot()
}

// CheckForUpdates queries GitHub Releases asynchronously for a newer version.
// When silent is true (e.g. startup background check), transient network errors stay hidden.
func (c *Controller) CheckForUpdates(silent bool) {
	c.mu.Lock()
	if c.closed || c.updater == nil {
		c.mu.Unlock()
		return
	}
	switch c.updateState.Status {
	case updater.StatusChecking, updater.StatusDownloading, updater.StatusInstalling:
		c.mu.Unlock()
		return
	}
	prevStatus := c.updateState.Status
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	c.updateCancel = cancel
	if !silent {
		c.updateState.Status = updater.StatusChecking
		c.updateState.Error = ""
		c.clearNoticeLocked()
	}
	c.mu.Unlock()

	if !silent {
		c.emitSnapshot()
	}

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer cancel()

		rel, hasUpdate, err := c.updater.Check(ctx)

		c.mu.Lock()
		c.updateCancel = nil
		if c.closed {
			c.mu.Unlock()
			return
		}
		if err != nil {
			if silent {
				c.updateState.Status = prevStatus
			} else {
				c.updateState.Status = updater.StatusError
				c.updateState.Error = err.Error()
			}
			c.snapDirty.Store(true)
			c.mu.Unlock()
			if !silent {
				c.emitSnapshot()
			}
			return
		}

		c.updateState.Latest = rel
		c.updateState.CheckedAt = time.Now()
		c.updateState.Error = ""
		c.updateState.Progress = 0
		c.updateState.DownloadedBytes = 0
		if rel != nil {
			c.updateState.TotalBytes = rel.AssetSize
		}
		if hasUpdate {
			c.updateState.Status = updater.StatusAvailable
		} else {
			c.updateState.Status = updater.StatusUpToDate
		}
		c.snapDirty.Store(true)
		c.mu.Unlock()
		c.emitSnapshot()
	}()
}

// InstallUpdate downloads, verifies, and installs the discovered release, then requests app quit so
// the detached updater helper can swap the .app bundle and relaunch.
func (c *Controller) InstallUpdate() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("core: controller is closed")
	}
	if c.updater == nil || c.updateState.Latest == nil {
		c.mu.Unlock()
		return errors.New("updater: no release available to install")
	}
	if c.updateState.Status == updater.StatusDownloading || c.updateState.Status == updater.StatusInstalling {
		c.mu.Unlock()
		return nil
	}
	rel := *c.updateState.Latest
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	c.updateCancel = cancel
	c.updateState.Status = updater.StatusDownloading
	c.updateState.Progress = 0
	c.updateState.DownloadedBytes = 0
	c.updateState.TotalBytes = rel.AssetSize
	c.updateState.Error = ""
	c.lastUpdateProgressEmit = time.Time{}
	c.clearNoticeLocked()
	c.mu.Unlock()

	c.emitSnapshot()

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer cancel()

		err := c.updater.Install(ctx, rel, func(downloaded, total int64) {
			now := time.Now()
			var prog float64
			if total > 0 {
				prog = float64(downloaded) / float64(total)
				if prog > 1 {
					prog = 1
				}
			}
			c.mu.Lock()
			if c.closed || c.updateState.Status != updater.StatusDownloading {
				c.mu.Unlock()
				return
			}
			c.updateState.DownloadedBytes = downloaded
			if total > 0 {
				c.updateState.TotalBytes = total
			}
			c.updateState.Progress = prog
			c.snapDirty.Store(true)
			shouldEmit := c.lastUpdateProgressEmit.IsZero() || now.Sub(c.lastUpdateProgressEmit) >= 100*time.Millisecond || (total > 0 && downloaded >= total)
			if shouldEmit {
				c.lastUpdateProgressEmit = now
			}
			c.mu.Unlock()
			if shouldEmit {
				c.emitSnapshot()
			}
		})

		c.mu.Lock()
		c.updateCancel = nil
		if c.closed {
			c.mu.Unlock()
			return
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || c.updateState.Status == updater.StatusAvailable {
				if c.updateState.Status != updater.StatusAvailable {
					c.updateState.Status = updater.StatusAvailable
					c.updateState.Progress = 0
					c.updateState.DownloadedBytes = 0
					c.updateState.Error = ""
				}
				c.mu.Unlock()
				return
			}
			c.updateState.Status = updater.StatusError
			c.updateState.Error = err.Error()
			c.setNoticeLocked(NoticeError, err.Error(), 0)
			c.mu.Unlock()
			c.emitSnapshot()
			return
		}
		c.updateState.Status = updater.StatusInstalling
		c.updateState.Progress = 1
		c.snapDirty.Store(true)
		quitHook := c.onRequestQuit
		c.mu.Unlock()

		c.emitSnapshot()
		if quitHook != nil {
			quitHook()
		}
	}()
	return nil
}

// CancelUpdate cancels an active update download and resets state back to StatusAvailable.
func (c *Controller) CancelUpdate() {
	c.mu.Lock()
	if c.closed || c.updateState.Status != updater.StatusDownloading {
		c.mu.Unlock()
		return
	}
	cancel := c.updateCancel
	c.updateCancel = nil
	c.updateState.Status = updater.StatusAvailable
	c.updateState.Progress = 0
	c.updateState.DownloadedBytes = 0
	c.updateState.Error = ""
	c.snapDirty.Store(true)
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	c.emitSnapshot()
}

// OpenURL validates that rawURL uses the https:// scheme and opens it in the default browser.
func (c *Controller) OpenURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" {
		err := fmt.Errorf("core: refusing to open non-https URL %q", rawURL)
		c.setNotice(err.Error())
		return err
	}

	c.mu.Lock()
	openFn := c.openURL
	c.mu.Unlock()

	if openFn == nil {
		err := errors.New("core: open URL handler unavailable")
		c.setNotice(err.Error())
		return err
	}
	if err := openFn(trimmed); err != nil {
		c.setNotice(err.Error())
		return err
	}
	return nil
}

// OpenReleasePage opens the latest release page (or repository releases page) in the browser.
func (c *Controller) OpenReleasePage() error {
	c.mu.Lock()
	target := "https://github.com/" + updater.DefaultRepo + "/releases"
	if c.updateState.Latest != nil && c.updateState.Latest.HTMLURL != "" {
		target = c.updateState.Latest.HTMLURL
	}
	openFn := c.openURL
	c.mu.Unlock()

	if openFn == nil {
		return errors.New("updater: open URL handler unavailable")
	}
	if err := openFn(target); err != nil {
		c.setNotice(err.Error())
		return err
	}
	return nil
}

// ResetAllSettings resets all configuration, audio preferences, key bindings, and saved remote to defaults.
func (c *Controller) ResetAllSettings() error {
	_ = c.ble.ForgetDevice()
	c.ble.SetAutoReconnect(true)
	if c.audio.IsTestTonePlaying() {
		c.audio.StopTestTone()
	}

	def := config.DefaultConfig()
	if st, err := c.startup.SetEnabled(false); err == nil {
		c.mu.Lock()
		c.startupState = st
		c.startupError = ""
		c.mu.Unlock()
	}

	devices, _ := c.audio.ListDevices()
	selectedUID := pickAudioDeviceUID("", devices)
	if selectedUID != "" {
		if err := c.audio.SelectDevice(selectedUID); err == nil {
			def.SelectedAudioDeviceUID = selectedUID
		} else {
			selectedUID = ""
		}
	}
	c.audio.SetVolumePercent(def.OutputVolumePercent)
	_ = c.audio.SetLocalMonitor(def.LocalMonitorEnabled)

	c.mu.Lock()
	c.cfg = def
	c.setAudioDevicesLocked(devices)
	c.selectedAudioUID = selectedUID
	c.testTonePlaying = false
	c.testToneAtom.Store(false)
	c.rebuildBindingTableLocked()
	c.syncMappingActiveLocked()
	c.clearNoticeLocked()
	c.saveConfigLocked()
	hook := c.onDockIconChange
	resolved := i18n.Resolve(def.Language)
	c.mu.Unlock()

	permissions.SyncMygoLocale(resolved)

	c.gesture.Reset()
	c.gesture.SetBindings(def.ButtonBindings)
	_ = c.applyVoiceKeyMapping()

	if hook != nil {
		hook(def.ShowDockIcon)
	}
	c.emitSnapshot()
	return nil
}

// HandleSystemSuspend safely tears down transient playback, held modifiers, and
// active gesture timers before macOS enters sleep.
func (c *Controller) HandleSystemSuspend() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	var stateChanged bool
	if c.testTonePlaying {
		c.testTonePlaying = false
		c.testToneAtom.Store(false)
		c.snapDirty.Store(true)
		stateChanged = true
	}
	var releaseMod bool
	var modCode uint16
	var modFlag uint64
	if c.modHeld {
		releaseMod = true
		modCode = c.modCode
		modFlag = c.modFlag
		c.modHeld = false
		stateChanged = true
	}
	var stopVoiceGen uint64
	if c.voiceActive {
		stopVoiceGen = c.voiceGen
		c.voiceGen++
		c.voiceActive = false
		stateChanged = true
	}
	c.mu.Unlock()

	if c.audio.IsTestTonePlaying() {
		c.audio.StopTestTone()
		stateChanged = true
	}
	if releaseMod {
		_ = c.input.SendModifierState(modCode, modFlag, false)
	}
	if stopVoiceGen != 0 {
		c.audio.ForceStopVoiceSession(stopVoiceGen)
	}
	c.lastButtonMask.Store(0)
	c.gesture.Reset()

	if stateChanged {
		c.emitSnapshot()
	}
}

// HandleSystemResume refreshes permissions, audio devices, HID remapping, and
// triggers BLE reconnection (after a short CoreBluetooth wake grace period) on wake.
func (c *Controller) HandleSystemResume() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	needReconnect := c.cfg.AutoReconnect && !c.remote.Connected
	delay := c.resumeReconnectDelay
	c.mu.Unlock()

	c.RequestRefreshPermissions()
	c.requestAudioRefresh()
	c.requestHIDMapApply()

	if needReconnect {
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			if delay > 0 {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-c.stopCh:
					return
				case <-timer.C:
				}
			} else {
				select {
				case <-c.stopCh:
					return
				default:
				}
			}
			c.mu.Lock()
			stillNeeded := !c.closed && c.cfg.AutoReconnect && !c.remote.Connected
			c.mu.Unlock()
			if stillNeeded {
				_ = c.ble.ReconnectNow()
			}
		}()
	}
}

func (c *Controller) handleBLEStateChange(st ble.DeviceState) {
	var needSave bool
	var needHIDMap bool
	var savedID, savedName string
	var savedModel atvv.RemoteModel

	c.mu.Lock()
	prevConnected := c.remote.Connected
	prevPhase := c.remote.Phase
	c.remote = st.Clone()
	c.snapDirty.Store(true)

	if st.Connected && st.Phase == ble.PhaseReady && st.PeripheralID != "" {
		if c.cfg.SavedRemote == nil ||
			c.cfg.SavedRemote.PeripheralID != st.PeripheralID ||
			c.cfg.SavedRemote.Name != st.Name ||
			c.cfg.SavedRemote.Model != string(st.Model) {
			c.cfg.SavedRemote = &config.SavedRemote{
				Model:          string(st.Model),
				Name:           st.Name,
				IdentifierHash: st.IdentifierHash,
				PeripheralID:   st.PeripheralID,
			}
			c.saveConfigLocked()
			needSave = true
			savedID = st.PeripheralID
			savedName = st.Name
			savedModel = st.Model
		}
		if !prevConnected || prevPhase != ble.PhaseReady {
			needHIDMap = true
		}
	}
	c.mu.Unlock()

	if needSave {
		c.ble.SetSavedPeripheral(savedID, savedName, savedModel)
	}
	if needHIDMap {
		c.requestHIDMapApply()
	}
	c.emitSnapshot()
}

func (c *Controller) handleVoiceStart(gen uint64) {
	c.audio.BeginVoiceSession(gen)

	c.mu.Lock()
	c.voiceGen = gen
	c.voiceActive = true
	mode := c.cfg.VoiceKeyMode
	fnTap := c.cfg.VoiceFnTapMode

	var releasePrev bool
	var prevCode uint16
	var prevFlag uint64
	if c.modHeld {
		releasePrev = true
		prevCode = c.modCode
		prevFlag = c.modFlag
		c.modHeld = false
	}

	var sendTap bool
	var holdNew bool
	var newCode uint16
	var newFlag uint64
	if mode == config.VoiceKeyFn {
		if fnTap {
			sendTap = true
		}
	} else if code, flag, ok := input.VoiceModifierSpec(mode); ok {
		holdNew = true
		newCode = code
		newFlag = flag
		c.modHeld = true
		c.modCode = code
		c.modFlag = flag
	}
	c.mu.Unlock()

	if releasePrev {
		_ = c.input.SendModifierState(prevCode, prevFlag, false)
	}
	if sendTap {
		c.enqueueVoiceFnTap("start")
	} else if holdNew {
		if err := c.input.SendModifierState(newCode, newFlag, true); err != nil {
			c.logger.Printf("voice modifier down warning: %v", err)
		}
	}
}

func (c *Controller) handleVoicePCM(gen uint64, samples []int16) {
	c.audio.EnqueueVoicePCM(gen, samples)
}

func (c *Controller) handleVoiceStop(gen uint64, reason atvv.StopReason) {
	if reason == atvv.StopReasonRemoteRelease {
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			c.audio.EndVoiceSessionDrain(gen, voiceDrainTimeout)
			c.finishVoiceTrigger(gen)
		}()
		return
	}

	c.audio.ForceStopVoiceSession(gen)
	c.finishVoiceTrigger(gen)
}

func (c *Controller) finishVoiceTrigger(gen uint64) {
	c.mu.Lock()
	if c.closed || c.voiceGen != gen {
		c.mu.Unlock()
		return
	}
	c.voiceActive = false
	mode := c.cfg.VoiceKeyMode
	fnTap := c.cfg.VoiceFnTapMode

	var sendTap bool
	var releaseMod bool
	var modCode uint16
	var modFlag uint64

	if mode == config.VoiceKeyFn && fnTap {
		sendTap = true
	} else if c.modHeld {
		releaseMod = true
		modCode = c.modCode
		modFlag = c.modFlag
		c.modHeld = false
	}
	c.mu.Unlock()

	if sendTap {
		c.enqueueVoiceFnTap("stop")
	} else if releaseMod {
		if err := c.input.SendModifierState(modCode, modFlag, false); err != nil {
			c.logger.Printf("voice modifier up warning: %v", err)
		}
	}
}

func (c *Controller) handleAudioLevel(lvl audio.LevelSnapshot) {
	// Lock-free hot path: store instantaneous metering atomically with zero mutex contention.
	c.storeAudioLevel(lvl)

	nowNano := time.Now().UnixNano()
	lastNano := c.lastLevelEmitNano.Load()
	shouldEmitLevel := !lvl.Active || lastNano == 0 || (nowNano-lastNano) >= int64(levelEmitMinSpacing)
	if shouldEmitLevel {
		c.lastLevelEmitNano.Store(nowNano)
	}

	toneNow := c.audio.IsTestTonePlaying()
	toneChanged := c.testToneAtom.Load() != toneNow
	if toneChanged {
		c.mu.Lock()
		if c.testTonePlaying != toneNow {
			c.testTonePlaying = toneNow
			c.testToneAtom.Store(toneNow)
			c.snapDirty.Store(true)
		} else {
			toneChanged = false
		}
		c.mu.Unlock()
	}

	if shouldEmitLevel {
		c.emitLevel(lvl)
	}
	if toneChanged {
		c.emitSnapshot()
	}
}

func (c *Controller) handleHIDReport(usages []uint16) {
	enabled := c.mappingActive.Load()
	if c.buttonSubsSnap.Load() != nil {
		mask := keymap.UsagesToMask(usages)
		prev := uint16(c.lastButtonMask.Swap(uint32(mask)))
		toRelease := prev &^ mask
		toPress := mask &^ prev

		if toRelease != 0 || toPress != 0 {
			now := time.Now()
			for i := 0; i < keymap.ButtonCount; i++ {
				if toRelease&(uint16(1)<<uint(i)) != 0 {
					c.emitButtonActivity(ButtonActivity{
						Button:  keymap.ButtonByIndex(i),
						Pressed: false,
						At:      now,
					})
				}
			}
			for i := 0; i < keymap.ButtonCount; i++ {
				if toPress&(uint16(1)<<uint(i)) != 0 {
					c.emitButtonActivity(ButtonActivity{
						Button:  keymap.ButtonByIndex(i),
						Pressed: true,
						At:      now,
					})
				}
			}
		}
	}
	if !enabled {
		return
	}

	c.gesture.HandleHIDUsages(usages)
}

func (c *Controller) handleHIDStatusChange(st hid.Status) {
	c.mu.Lock()
	prevConnected := c.hidStatus.Connected
	c.hidStatus = st
	c.snapDirty.Store(true)
	c.mu.Unlock()

	if st.Connected && (!prevConnected || !st.VoiceRemapActive) {
		c.requestHIDMapApply()
	}
	c.emitSnapshot()
}

func (c *Controller) handleGestureEvent(ev keymap.GestureEvent) {
	if !c.mappingActive.Load() {
		return
	}
	btnIdx := keymap.ButtonIndex(ev.Button)
	trigSlot := triggerToSlot(ev.Trigger)
	if btnIdx < 0 || trigSlot < 0 {
		return
	}
	tbl := c.bindingTable.Load()
	if tbl == nil {
		return
	}
	binding := tbl[btnIdx][trigSlot]
	if binding.Action == "" || binding.Action == config.ActionDisabled {
		return
	}

	if c.buttonSubsSnap.Load() != nil {
		pressed := (uint16(c.lastButtonMask.Load()) & (uint16(1) << uint(btnIdx))) != 0
		c.emitButtonActivity(ButtonActivity{
			Button:  ev.Button,
			Trigger: ev.Trigger,
			Pressed: pressed,
			At:      time.Now(),
		})
	}

	select {
	case c.actionCh <- binding:
	default:
		c.logger.Printf("action queue full, dropping binding %s", binding.Action)
	}
}

func (c *Controller) actionWorker() {
	defer c.wg.Done()
	for {
		select {
		case <-c.stopCh:
			return
		case binding := <-c.actionCh:
			c.mu.Lock()
			closed := c.closed
			c.mu.Unlock()
			if closed {
				return
			}
			if err := c.input.Execute(binding); err != nil {
				c.logger.Printf("execute binding %s failed: %v", binding.Action, err)
			}
		}
	}
}

func (c *Controller) voiceTapWorker() {
	defer c.wg.Done()
	for {
		select {
		case <-c.stopCh:
			return
		case phase := <-c.voiceTapCh:
			c.mu.Lock()
			closed := c.closed
			c.mu.Unlock()
			if closed {
				return
			}
			if err := c.input.SendModifierTap(input.KeyCodeFn, input.ModFn); err != nil {
				c.logger.Printf("voice fn tap %s warning: %v", phase, err)
			}
		}
	}
}

func (c *Controller) enqueueVoiceFnTap(phase string) {
	c.mu.Lock()
	started := c.started
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return
	}
	if !started {
		if err := c.input.SendModifierTap(input.KeyCodeFn, input.ModFn); err != nil {
			c.logger.Printf("voice fn tap %s warning: %v", phase, err)
		}
		return
	}
	select {
	case c.voiceTapCh <- phase:
	default:
		c.logger.Printf("voice fn tap queue full, dropping %s tap", phase)
	}
}

func (c *Controller) permWorker() {
	defer c.wg.Done()
	for {
		select {
		case <-c.stopCh:
			return
		case <-c.permReqCh:
			c.mu.Lock()
			closed := c.closed
			c.mu.Unlock()
			if closed {
				return
			}
			c.RefreshPermissions()
		}
	}
}

func (c *Controller) hidMapWorker() {
	defer c.wg.Done()
	for {
		select {
		case <-c.stopCh:
			return
		case <-c.hidMapCh:
			c.mu.Lock()
			closed := c.closed
			c.mu.Unlock()
			if closed {
				return
			}
			_ = c.applyVoiceKeyMapping()
			c.emitSnapshot()
		}
	}
}

func (c *Controller) audioRefreshWorker() {
	defer c.wg.Done()
	var timer *time.Timer
	var timerC <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		select {
		case <-c.stopCh:
			return
		case <-c.audioRefreshCh:
			if timer == nil {
				timer = time.NewTimer(audioRefreshDebounce)
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(audioRefreshDebounce)
			}
			timerC = timer.C
		case <-timerC:
			timerC = nil
			c.mu.Lock()
			closed := c.closed
			c.mu.Unlock()
			if closed {
				return
			}
			_ = c.RefreshAudioDevices()
		}
	}
}

func (c *Controller) requestAudioRefresh() {
	select {
	case c.audioRefreshCh <- struct{}{}:
	default:
	}
}

func (c *Controller) requestHIDMapApply() {
	select {
	case c.hidMapCh <- struct{}{}:
	default:
	}
}

func (c *Controller) applyVoiceKeyMapping() error {
	c.mu.Lock()
	mode := c.cfg.VoiceKeyMode
	fnTap := c.cfg.VoiceFnTapMode
	suppressPower := c.cfg.CustomMappingEnabled
	hidConnected := c.hidStatus.Connected
	bleConnected := c.remote.Connected
	c.mu.Unlock()

	err := c.hid.ApplyVoiceKeyMapping(mode, fnTap, suppressPower)
	c.mu.Lock()
	c.hidStatus = c.hid.Status()
	c.snapDirty.Store(true)
	if err != nil {
		if (hidConnected || bleConnected) && !strings.Contains(err.Error(), "no matching Xiaomi HID service found") {
			c.setNoticeLocked(NoticeError, fmt.Sprintf("HID voice remap: %v", err), 0)
		}
	}
	c.mu.Unlock()
	return err
}

func (c *Controller) setAudioDevicesLocked(devices []audio.DeviceInfo) {
	if len(devices) > 0 {
		cp := make([]audio.DeviceInfo, len(devices))
		copy(cp, devices)
		c.audioDevices = cp
	} else {
		c.audioDevices = nil
	}
	pref := audio.FindPreferredVirtualDevice(c.audioDevices)
	if pref != nil {
		c.hasVirtualAudioChannel = true
		c.virtualChannelKind = pref.ChannelKind
		c.preferredVirtualName = pref.Name
	} else {
		c.hasVirtualAudioChannel = false
		c.virtualChannelKind = audio.ChannelNone
		c.preferredVirtualName = ""
	}
	activeXiaomiMic := false
	for _, d := range c.audioDevices {
		if d.ChannelKind == audio.ChannelXiaomiMic2ch || strings.EqualFold(d.UID, audio.XiaomiMicDriverUID) {
			activeXiaomiMic = true
			break
		}
	}
	c.bundledDriver.ActiveInAudio = activeXiaomiMic
	c.snapDirty.Store(true)
}

func (c *Controller) clearNoticeSilent() {
	c.mu.Lock()
	c.clearNoticeLocked()
	c.mu.Unlock()
}

func (c *Controller) saveConfigLocked() {
	c.cfgSnap = cloneConfig(c.cfg)
	c.snapDirty.Store(true)
	if c.cfgPath == "" {
		return
	}
	if c.cfgLoadFailed {
		if err := backupCorruptConfig(c.cfgPath); err != nil {
			c.logger.Printf("backup corrupt config warning: %v", err)
		}
	}
	if err := config.SaveTo(c.cfgPath, c.cfg); err != nil {
		c.cfgDirty = true
		c.logger.Printf("save config failed: %v", err)
		return
	}
	c.cfgLoadFailed = false
	c.cfgDirty = false
}

func backupCorruptConfig(cfgPath string) error {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return os.WriteFile(cfgPath+".corrupt.bak", data, 0o600)
}

func pickAudioDeviceUID(preferredUID string, devices []audio.DeviceInfo) string {
	if preferredUID != "" && containsDeviceUID(devices, preferredUID) {
		return preferredUID
	}
	for _, d := range devices {
		if d.IsRecommended {
			return d.UID
		}
	}
	for _, d := range devices {
		if d.IsVirtual {
			return d.UID
		}
	}
	if len(devices) > 0 {
		return devices[0].UID
	}
	return ""
}

func containsDeviceUID(devices []audio.DeviceInfo, uid string) bool {
	_, ok := findDeviceByUID(devices, uid)
	return ok
}

func findDeviceByUID(devices []audio.DeviceInfo, uid string) (audio.DeviceInfo, bool) {
	for _, d := range devices {
		if d.UID == uid {
			return d, true
		}
	}
	return audio.DeviceInfo{}, false
}

func cloneConfig(src config.Config) config.Config {
	out := src
	out.ButtonBindings = cloneBindings(src.ButtonBindings)
	if src.SavedRemote != nil {
		sr := *src.SavedRemote
		out.SavedRemote = &sr
	}
	return out
}

func cloneBinding(b config.ButtonBinding) config.ButtonBinding {
	if b.Shortcut != nil {
		sc := *b.Shortcut
		b.Shortcut = &sc
	}
	return b
}

func cloneBindings(src map[string]map[config.ButtonTrigger]config.ButtonBinding) map[string]map[config.ButtonTrigger]config.ButtonBinding {
	if src == nil {
		return nil
	}
	dst := make(map[string]map[config.ButtonTrigger]config.ButtonBinding, len(src))
	for btn, triggers := range src {
		inner := make(map[config.ButtonTrigger]config.ButtonBinding, len(triggers))
		for tr, b := range triggers {
			inner[tr] = cloneBinding(b)
		}
		dst[btn] = inner
	}
	return dst
}
