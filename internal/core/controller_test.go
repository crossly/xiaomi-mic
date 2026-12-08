package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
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

type mockBLE struct {
	mu           sync.Mutex
	cb           ble.Callbacks
	state        ble.DeviceState
	started      bool
	closed       bool
	autoReconn   bool
	savedID      string
	savedName    string
	savedModel   atvv.RemoteModel
	scanCalls    int
	stopScan     int
	connectCalls []string
	reconnCalls  int
	disconnCalls int
	forgetCalls  int
	batteryCalls int
}

func newMockBLE() *mockBLE {
	return &mockBLE{
		state: ble.DeviceState{
			Phase:      ble.PhaseStopped,
			Power:      ble.PowerOn,
			Model:      atvv.ModelUnknown,
			PowerState: atvv.PowerStateUnknown,
		},
	}
}

func (m *mockBLE) UpdateCallbacks(cb ble.Callbacks) {
	m.mu.Lock()
	m.cb = cb
	m.mu.Unlock()
}

func (m *mockBLE) State() ble.DeviceState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.Clone()
}

func (m *mockBLE) Start() error {
	m.mu.Lock()
	m.started = true
	m.mu.Unlock()
	return nil
}

func (m *mockBLE) Stop() {
	m.mu.Lock()
	m.started = false
	m.state.Phase = ble.PhaseStopped
	m.state.Connected = false
	m.mu.Unlock()
}

func (m *mockBLE) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	return nil
}

func (m *mockBLE) StartScan() error {
	m.mu.Lock()
	m.scanCalls++
	m.state.Phase = ble.PhaseScanning
	st := m.state.Clone()
	cb := m.cb
	m.mu.Unlock()
	if cb.OnStateChange != nil {
		cb.OnStateChange(st)
	}
	return nil
}

func (m *mockBLE) StopScan() error {
	m.mu.Lock()
	m.stopScan++
	if m.state.Phase == ble.PhaseScanning {
		m.state.Phase = ble.PhaseStopped
	}
	st := m.state.Clone()
	cb := m.cb
	m.mu.Unlock()
	if cb.OnStateChange != nil {
		cb.OnStateChange(st)
	}
	return nil
}

func (m *mockBLE) Connect(peripheralID string) error {
	m.mu.Lock()
	m.connectCalls = append(m.connectCalls, peripheralID)
	m.state.Connected = true
	m.state.Phase = ble.PhaseReady
	m.state.PeripheralID = peripheralID
	m.state.IdentifierHash = config.HashIdentity(peripheralID)
	m.state.Name = "Xiaomi Remote"
	m.state.Model = atvv.ModelRC003
	st := m.state.Clone()
	cb := m.cb
	m.mu.Unlock()
	if cb.OnStateChange != nil {
		cb.OnStateChange(st)
	}
	return nil
}

func (m *mockBLE) ReconnectNow() error {
	m.mu.Lock()
	m.reconnCalls++
	m.mu.Unlock()
	return nil
}

func (m *mockBLE) Disconnect() error {
	m.mu.Lock()
	m.disconnCalls++
	m.state.Connected = false
	m.state.Phase = ble.PhaseStopped
	st := m.state.Clone()
	cb := m.cb
	m.mu.Unlock()
	if cb.OnStateChange != nil {
		cb.OnStateChange(st)
	}
	return nil
}

func (m *mockBLE) ForgetDevice() error {
	m.mu.Lock()
	m.forgetCalls++
	m.savedID = ""
	m.savedName = ""
	m.savedModel = atvv.ModelUnknown
	m.state.Connected = false
	m.state.Phase = ble.PhaseStopped
	m.state.PeripheralID = ""
	m.state.IdentifierHash = ""
	m.state.Name = ""
	st := m.state.Clone()
	cb := m.cb
	m.mu.Unlock()
	if cb.OnStateChange != nil {
		cb.OnStateChange(st)
	}
	return nil
}

func (m *mockBLE) RefreshBattery() error {
	m.mu.Lock()
	m.batteryCalls++
	m.mu.Unlock()
	return nil
}

func (m *mockBLE) SetAutoReconnect(enabled bool) {
	m.mu.Lock()
	m.autoReconn = enabled
	m.mu.Unlock()
}

func (m *mockBLE) SetSavedPeripheral(id, name string, model atvv.RemoteModel) {
	m.mu.Lock()
	m.savedID = id
	m.savedName = name
	m.savedModel = model
	m.mu.Unlock()
}

func (m *mockBLE) emitVoiceStart(gen uint64) {
	m.mu.Lock()
	cb := m.cb
	m.mu.Unlock()
	if cb.OnVoiceStart != nil {
		cb.OnVoiceStart(gen)
	}
}

func (m *mockBLE) emitVoicePCM(gen uint64, samples []int16) {
	m.mu.Lock()
	cb := m.cb
	m.mu.Unlock()
	if cb.OnVoicePCM != nil {
		cb.OnVoicePCM(gen, samples)
	}
}

func (m *mockBLE) emitVoiceStop(gen uint64, reason atvv.StopReason) {
	m.mu.Lock()
	cb := m.cb
	m.mu.Unlock()
	if cb.OnVoiceStop != nil {
		cb.OnVoiceStop(gen, reason)
	}
}

type mockAudio struct {
	mu           sync.Mutex
	devices      []audio.DeviceInfo
	selected     *audio.DeviceInfo
	volume       int
	monitor      bool
	tonePlaying  bool
	onLevel      func(audio.LevelSnapshot)
	begins       []uint64
	enqueued     int
	drains       []uint64
	forceStops   []uint64
	drainDelay   time.Duration
	events       []string
	closed       bool
}

func newMockAudio(devs []audio.DeviceInfo) *mockAudio {
	return &mockAudio{
		devices: devs,
		volume:  100,
	}
}

func (a *mockAudio) ListDevices() ([]audio.DeviceInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]audio.DeviceInfo, len(a.devices))
	copy(out, a.devices)
	return out, nil
}

func (a *mockAudio) SelectDevice(uid string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, d := range a.devices {
		if d.UID == uid {
			cp := d
			a.selected = &cp
			return nil
		}
	}
	return nil
}

func (a *mockAudio) SelectedDevice() *audio.DeviceInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.selected == nil {
		return nil
	}
	cp := *a.selected
	return &cp
}

func (a *mockAudio) SetVolumePercent(percent int) {
	a.mu.Lock()
	a.volume = percent
	a.mu.Unlock()
}

func (a *mockAudio) VolumePercent() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.volume
}

func (a *mockAudio) SetLocalMonitor(enabled bool) error {
	a.mu.Lock()
	a.monitor = enabled
	a.mu.Unlock()
	return nil
}

func (a *mockAudio) OnLevelChange(fn func(audio.LevelSnapshot)) {
	a.mu.Lock()
	a.onLevel = fn
	a.mu.Unlock()
}

func (a *mockAudio) BeginVoiceSession(gen uint64) {
	a.mu.Lock()
	a.begins = append(a.begins, gen)
	a.events = append(a.events, "audio:begin")
	a.mu.Unlock()
}

func (a *mockAudio) EnqueueVoicePCM(gen uint64, samples []int16) {
	a.mu.Lock()
	a.enqueued += len(samples)
	a.events = append(a.events, "audio:pcm")
	a.mu.Unlock()
}

func (a *mockAudio) EndVoiceSessionDrain(gen uint64, maxWait time.Duration) {
	a.mu.Lock()
	delay := a.drainDelay
	a.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	a.mu.Lock()
	a.drains = append(a.drains, gen)
	a.events = append(a.events, "audio:drain")
	a.mu.Unlock()
}

func (a *mockAudio) ForceStopVoiceSession(gen uint64) {
	a.mu.Lock()
	a.forceStops = append(a.forceStops, gen)
	a.events = append(a.events, "audio:force_stop")
	a.mu.Unlock()
}

func (a *mockAudio) PlayTestTone() error {
	a.mu.Lock()
	a.tonePlaying = true
	a.mu.Unlock()
	return nil
}

func (a *mockAudio) StopTestTone() {
	a.mu.Lock()
	a.tonePlaying = false
	a.mu.Unlock()
}

func (a *mockAudio) IsTestTonePlaying() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tonePlaying
}

func (a *mockAudio) Close() error {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	return nil
}

func (a *mockAudio) emitLevel(lvl audio.LevelSnapshot) {
	a.mu.Lock()
	fn := a.onLevel
	a.mu.Unlock()
	if fn != nil {
		fn(lvl)
	}
}

type hidApplyCall struct {
	mode          config.VoiceKeyMode
	fnTapMode     bool
	suppressPower bool
}

type mockHID struct {
	mu           sync.Mutex
	onReport     func([]uint16)
	onStatus     func(hid.Status)
	status       hid.Status
	started      bool
	closed       bool
	applyCalls   []hidApplyCall
	restoreCalls int
}

func newMockHID() *mockHID {
	return &mockHID{
		status: hid.Status{Mode: hid.CaptureInactive},
	}
}

func (h *mockHID) SetCallbacks(onReport func([]uint16), onStatus func(hid.Status)) {
	h.mu.Lock()
	h.onReport = onReport
	h.onStatus = onStatus
	h.mu.Unlock()
}

func (h *mockHID) Start() error {
	h.mu.Lock()
	h.started = true
	h.mu.Unlock()
	return nil
}

func (h *mockHID) Stop() {
	h.mu.Lock()
	h.started = false
	h.mu.Unlock()
}

func (h *mockHID) Close() error {
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
	return nil
}

func (h *mockHID) Status() hid.Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.status
}

func (h *mockHID) ApplyVoiceKeyMapping(mode config.VoiceKeyMode, fnTapMode bool, suppressPower bool) error {
	h.mu.Lock()
	h.applyCalls = append(h.applyCalls, hidApplyCall{
		mode:          mode,
		fnTapMode:     fnTapMode,
		suppressPower: suppressPower,
	})
	h.status.VoiceRemapActive = true
	h.status.PowerSuppressed = suppressPower
	h.mu.Unlock()
	return nil
}

func (h *mockHID) RestoreVoiceKeyMapping() error {
	h.mu.Lock()
	h.restoreCalls++
	h.status.VoiceRemapActive = false
	h.status.PowerSuppressed = false
	h.mu.Unlock()
	return nil
}

func (h *mockHID) emitReport(usages []uint16) {
	h.mu.Lock()
	fn := h.onReport
	h.mu.Unlock()
	if fn != nil {
		fn(usages)
	}
}

type modStateCall struct {
	keyCode uint16
	flag    uint64
	down    bool
}

type modTapCall struct {
	keyCode uint16
	flag    uint64
}

type mockInjector struct {
	mu       sync.Mutex
	executed []config.ButtonBinding
	modCalls []modStateCall
	tapCalls []modTapCall
	tapDelay time.Duration
	eventsMu *sync.Mutex
	events   *[]string
}

func (i *mockInjector) appendEvent(ev string) {
	if i.events == nil {
		return
	}
	if i.eventsMu != nil {
		i.eventsMu.Lock()
		*i.events = append(*i.events, ev)
		i.eventsMu.Unlock()
		return
	}
	*i.events = append(*i.events, ev)
}

func (i *mockInjector) Execute(binding config.ButtonBinding) error {
	i.mu.Lock()
	i.executed = append(i.executed, binding)
	i.mu.Unlock()
	return nil
}

func (i *mockInjector) SendModifierState(keyCode uint16, flag uint64, down bool) error {
	i.mu.Lock()
	i.modCalls = append(i.modCalls, modStateCall{keyCode: keyCode, flag: flag, down: down})
	i.mu.Unlock()
	if down {
		i.appendEvent("mod:down")
	} else {
		i.appendEvent("mod:up")
	}
	return nil
}

func (i *mockInjector) SendModifierTap(keyCode uint16, flag uint64) error {
	i.mu.Lock()
	delay := i.tapDelay
	i.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	i.mu.Lock()
	i.tapCalls = append(i.tapCalls, modTapCall{keyCode: keyCode, flag: flag})
	i.mu.Unlock()
	i.appendEvent("mod:tap")
	return nil
}

type mockPerms struct {
	mu           sync.Mutex
	snap         permissions.Snapshot
	requestCount int
	openSettings []permissions.Kind
}

func (p *mockPerms) Probe() permissions.Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snap
}

func (p *mockPerms) Request(kind permissions.Kind) bool {
	p.mu.Lock()
	p.requestCount++
	switch kind {
	case permissions.KindBluetooth:
		p.snap.Bluetooth = permissions.StatusGranted
	case permissions.KindInputMonitoring:
		p.snap.InputMonitoring = permissions.StatusGranted
	case permissions.KindAccessibility:
		p.snap.Accessibility = permissions.StatusGranted
	case permissions.KindMicrophone:
		p.snap.Microphone = permissions.StatusGranted
	}
	p.mu.Unlock()
	return true
}

func (p *mockPerms) OpenSettings(kind permissions.Kind) error {
	p.mu.Lock()
	p.openSettings = append(p.openSettings, kind)
	p.mu.Unlock()
	return nil
}

type mockStartup struct {
	mu    sync.Mutex
	state startup.State
	opens int
}

func (s *mockStartup) Status() startup.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *mockStartup) SetEnabled(enabled bool) (startup.State, error) {
	s.mu.Lock()
	if enabled {
		s.state = startup.StateEnabled
	} else {
		s.state = startup.StateNotRegistered
	}
	st := s.state
	s.mu.Unlock()
	return st, nil
}

func (s *mockStartup) OpenLoginItemsSettings() error {
	s.mu.Lock()
	s.opens++
	s.mu.Unlock()
	return nil
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestControllerStartAutoSelectsRecommendedVirtualDevice(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.OutputVolumePercent = 150
	cfg.LocalMonitorEnabled = true
	if err := config.SaveTo(cfgPath, cfg); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	devices := []audio.DeviceInfo{
		{ID: 10, UID: "virtual-rec", Name: "MiRemoteVBridge", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true},
		{ID: 20, UID: "builtin-spk", Name: "MacBook Speakers", OutputChannels: 2},
	}

	bleMock := newMockBLE()
	audioMock := newMockAudio(devices)
	hidMock := newMockHID()
	injMock := &mockInjector{}
	permsMock := &mockPerms{snap: permissions.Snapshot{
		Bluetooth:       permissions.StatusGranted,
		InputMonitoring: permissions.StatusGranted,
		Accessibility:   permissions.StatusGranted,
		Microphone:      permissions.StatusGranted,
	}}
	startupMock := &mockStartup{state: startup.StateNotRegistered}

	ctrl := NewControllerWithDeps(cfgPath, Deps{
		BLE:         bleMock,
		Audio:       audioMock,
		HID:         hidMock,
		Input:       injMock,
		Permissions: permsMock,
		Startup:     startupMock,
	})
	defer func() { _ = ctrl.Close() }()

	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	snap := ctrl.Snapshot()
	if snap.SelectedAudioUID != "virtual-rec" {
		t.Fatalf("SelectedAudioUID = %q, want virtual-rec", snap.SelectedAudioUID)
	}
	if audioMock.VolumePercent() != 150 {
		t.Fatalf("VolumePercent = %d, want 150", audioMock.VolumePercent())
	}
	if !audioMock.monitor {
		t.Fatal("expected local monitor enabled")
	}
	if !snap.Permissions.AllCoreGranted() {
		t.Fatal("expected AllCoreGranted true")
	}
	waitUntil(t, time.Second, func() bool {
		hidMock.mu.Lock()
		defer hidMock.mu.Unlock()
		return len(hidMock.applyCalls) >= 1
	})
}

func TestControllerVoiceStreamingAndTriggerModes(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	bleMock := newMockBLE()
	audioMock := newMockAudio(nil)
	audioMock.drainDelay = 20 * time.Millisecond
	hidMock := newMockHID()
	injMock := &mockInjector{eventsMu: &audioMock.mu, events: &audioMock.events}
	permsMock := &mockPerms{}
	startupMock := &mockStartup{state: startup.StateNotRegistered}

	ctrl := NewControllerWithDeps(cfgPath, Deps{
		BLE:         bleMock,
		Audio:       audioMock,
		HID:         hidMock,
		Input:       injMock,
		Permissions: permsMock,
		Startup:     startupMock,
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	// 1. Fn Tap Mode (Typeless): tap on start, drain 750ms on release, second tap after drain!
	if err := ctrl.SetVoiceKeyMode(config.VoiceKeyFn); err != nil {
		t.Fatalf("SetVoiceKeyMode: %v", err)
	}
	if err := ctrl.SetVoiceFnTapMode(true); err != nil {
		t.Fatalf("SetVoiceFnTapMode: %v", err)
	}

	bleMock.emitVoiceStart(1)
	bleMock.emitVoicePCM(1, []int16{100, -100, 200})
	bleMock.emitVoiceStop(1, atvv.StopReasonRemoteRelease)

	waitUntil(t, time.Second, func() bool {
		injMock.mu.Lock()
		defer injMock.mu.Unlock()
		return len(injMock.tapCalls) == 2
	})

	audioMock.mu.Lock()
	drains := append([]uint64(nil), audioMock.drains...)
	events := append([]string(nil), audioMock.events...)
	audioMock.mu.Unlock()
	if len(drains) != 1 || drains[0] != 1 {
		t.Fatalf("drains = %v, want [1]", drains)
	}
	// Verify second tap happened AFTER drain completed.
	drainIdx, lastTapIdx := -1, -1
	for idx, ev := range events {
		if ev == "audio:drain" {
			drainIdx = idx
		}
		if ev == "mod:tap" {
			lastTapIdx = idx
		}
	}
	if drainIdx < 0 || lastTapIdx <= drainIdx {
		t.Fatalf("expected second mod:tap after audio:drain, got events=%v", events)
	}

	// 2. Non-Fn modifier mode + timeout force-stop.
	if err := ctrl.SetVoiceKeyMode(config.VoiceKeyLeftCommand); err != nil {
		t.Fatalf("SetVoiceKeyMode(left_command): %v", err)
	}
	bleMock.emitVoiceStart(2)
	bleMock.emitVoiceStop(2, atvv.StopReasonRemoteTimeout)

	audioMock.mu.Lock()
	forces := append([]uint64(nil), audioMock.forceStops...)
	audioMock.mu.Unlock()
	if len(forces) != 1 || forces[0] != 2 {
		t.Fatalf("forceStops = %v, want [2]", forces)
	}

	injMock.mu.Lock()
	mods := append([]modStateCall(nil), injMock.modCalls...)
	injMock.mu.Unlock()
	if len(mods) != 2 || !mods[0].down || mods[1].down || mods[0].keyCode != input.KeyCodeLeftCommand {
		t.Fatalf("unexpected modifier calls: %+v", mods)
	}
}

func TestControllerHIDMappingRequiresPermissionAndEnabledFlag(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	bleMock := newMockBLE()
	audioMock := newMockAudio(nil)
	hidMock := newMockHID()
	injMock := &mockInjector{}
	permsMock := &mockPerms{snap: permissions.Snapshot{
		Bluetooth:       permissions.StatusGranted,
		InputMonitoring: permissions.StatusDenied,
		Accessibility:   permissions.StatusGranted,
	}}
	startupMock := &mockStartup{state: startup.StateNotRegistered}

	ctrl := NewControllerWithDeps(cfgPath, Deps{
		BLE:         bleMock,
		Audio:       audioMock,
		HID:         hidMock,
		Input:       injMock,
		Permissions: permsMock,
		Startup:     startupMock,
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	// Custom mapping disabled -> HID report ignored.
	hidMock.emitReport([]uint16{keymap.ButtonOK.HIDUsage()})
	hidMock.emitReport(nil)
	time.Sleep(25 * time.Millisecond)

	injMock.mu.Lock()
	if len(injMock.executed) != 0 {
		t.Fatalf("expected 0 executions while disabled, got %+v", injMock.executed)
	}
	injMock.mu.Unlock()

	// Enabled, but InputMonitoring denied -> still ignored.
	ctrl.SetCustomMappingEnabled(true)
	hidMock.emitReport([]uint16{keymap.ButtonOK.HIDUsage()})
	hidMock.emitReport(nil)
	time.Sleep(25 * time.Millisecond)

	injMock.mu.Lock()
	if len(injMock.executed) != 0 {
		t.Fatalf("expected 0 executions without InputMonitoring, got %+v", injMock.executed)
	}
	injMock.mu.Unlock()

	// Grant InputMonitoring -> OK button executes ActionReturn.
	ctrl.RequestPermission(permissions.KindInputMonitoring)
	hidMock.emitReport([]uint16{keymap.ButtonOK.HIDUsage()})
	hidMock.emitReport(nil)

	waitUntil(t, time.Second, func() bool {
		injMock.mu.Lock()
		defer injMock.mu.Unlock()
		return len(injMock.executed) == 1
	})
	injMock.mu.Lock()
	gotAction := injMock.executed[0].Action
	injMock.mu.Unlock()
	if gotAction != config.ActionReturn {
		t.Fatalf("executed action = %q, want %q", gotAction, config.ActionReturn)
	}
}

func TestControllerSubscriptionsSettingsAndClose(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	bleMock := newMockBLE()
	audioMock := newMockAudio([]audio.DeviceInfo{
		{ID: 1, UID: "dev-1", Name: "Dev 1"},
		{ID: 2, UID: "dev-2", Name: "Dev 2"},
	})
	hidMock := newMockHID()
	injMock := &mockInjector{}
	permsMock := &mockPerms{}
	startupMock := &mockStartup{state: startup.StateNotRegistered}

	var dockHistory []bool
	ctrl := NewControllerWithDeps(cfgPath, Deps{
		BLE:         bleMock,
		Audio:       audioMock,
		HID:         hidMock,
		Input:       injMock,
		Permissions: permsMock,
		Startup:     startupMock,
		OnDockIconChange: func(show bool) {
			dockHistory = append(dockHistory, show)
		},
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	var subMu sync.Mutex
	var snaps []Snapshot
	unsub := ctrl.Subscribe(func(s Snapshot) {
		subMu.Lock()
		snaps = append(snaps, s)
		subMu.Unlock()
	})
	var levels []audio.LevelSnapshot
	unsubLvl := ctrl.SubscribeLevel(func(l audio.LevelSnapshot) {
		subMu.Lock()
		levels = append(levels, l)
		subMu.Unlock()
	})

	ctrl.SetLanguage(i18n.LangZhHans)
	if got := ctrl.Snapshot().ResolvedLang; got != i18n.LangZhHans {
		t.Fatalf("ResolvedLang = %q, want zh-Hans", got)
	}

	if err := ctrl.SelectAudioDevice("dev-2"); err != nil {
		t.Fatalf("SelectAudioDevice: %v", err)
	}
	ctrl.SetShowDockIcon(true)
	ctrl.SetAutoReconnect(false)
	ctrl.SetOpenPanelAtLaunch(true)
	if err := ctrl.SetLaunchAtLogin(true); err != nil {
		t.Fatalf("SetLaunchAtLogin: %v", err)
	}
	if err := ctrl.ConnectDevice("rem-1"); err != nil {
		t.Fatalf("ConnectDevice: %v", err)
	}

	if err := ctrl.ToggleTestTone(); err != nil {
		t.Fatalf("ToggleTestTone: %v", err)
	}
	if !ctrl.Snapshot().TestTonePlaying {
		t.Fatal("expected TestTonePlaying true")
	}
	// Simulate rapid audio frames -> throttled; inactive arrives immediately.
	audioMock.emitLevel(audio.LevelSnapshot{RMSdBFS: -12, Normalized: 0.8, Active: true})
	audioMock.emitLevel(audio.LevelSnapshot{RMSdBFS: -10, Normalized: 0.83, Active: true})
	audioMock.StopTestTone()
	audioMock.emitLevel(audio.LevelSnapshot{RMSdBFS: -60, Normalized: 0, Active: false})

	if ctrl.Snapshot().TestTonePlaying {
		t.Fatal("expected TestTonePlaying false after tone stopped")
	}

	subMu.Lock()
	lvlCount := len(levels)
	snapCount := len(snaps)
	subMu.Unlock()
	if lvlCount != 2 {
		t.Fatalf("level callbacks = %d, want 2 (1 active throttled + 1 inactive)", lvlCount)
	}
	if snapCount == 0 {
		t.Fatal("expected state snapshots")
	}

	unsub()
	unsubLvl()

	if err := ctrl.ForgetRemote(); err != nil {
		t.Fatalf("ForgetRemote: %v", err)
	}
	if ctrl.Snapshot().Config.SavedRemote != nil {
		t.Fatal("expected SavedRemote cleared")
	}

	if err := ctrl.ResetAllSettings(); err != nil {
		t.Fatalf("ResetAllSettings: %v", err)
	}
	if ctrl.Snapshot().Config.Language != i18n.LangSystem {
		t.Fatalf("expected reset language to system, got %q", ctrl.Snapshot().Config.Language)
	}

	if err := ctrl.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if hidMock.restoreCalls == 0 {
		t.Fatal("expected RestoreVoiceKeyMapping called on Close")
	}
	if !audioMock.closed || !bleMock.closed || !hidMock.closed {
		t.Fatal("expected all subsystems closed")
	}
	if len(dockHistory) < 2 {
		t.Fatalf("expected dock icon hook calls, got %v", dockHistory)
	}

	// Verify persisted config file exists and loads cleanly.
	loaded, err := config.LoadFrom(cfgPath)
	if err != nil {
		t.Fatalf("LoadFrom after Close: %v", err)
	}
	if loaded.Language != i18n.LangSystem {
		t.Fatalf("persisted language = %q, want system", loaded.Language)
	}
}

func TestControllerVirtualAudioChannelDetection(t *testing.T) {
	// 1. Missing virtual channel case.
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	audioMock := newMockAudio([]audio.DeviceInfo{
		{ID: 1, UID: "builtin-spk", Name: "MacBook Pro Speakers", OutputChannels: 2},
	})
	ctrl := NewControllerWithDeps(cfgPath, coreDepsWithMocks(newMockBLE(), audioMock, newMockHID(), &mockPerms{}))
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	snap := ctrl.Snapshot()
	if snap.HasVirtualAudioChannel {
		t.Fatalf("expected HasVirtualAudioChannel=false, got true (%q)", snap.PreferredVirtualName)
	}
	if snap.VirtualChannelKind != audio.ChannelNone {
		t.Fatalf("VirtualChannelKind = %q, want empty", snap.VirtualChannelKind)
	}

	// 2. RefreshAudioDevices picks up newly installed MiRemoteV 2ch.
	audioMock.mu.Lock()
	audioMock.devices = append(audioMock.devices, audio.DeviceInfo{
		ID:             2,
		UID:            "MiRemoteV2ch_UID",
		Name:           "MiRemoteV 2ch",
		OutputChannels: 2,
		InputChannels:  2,
		IsVirtual:      true,
		IsRecommended:  true,
		ChannelKind:    audio.ChannelMiRemoteV2ch,
	})
	audioMock.mu.Unlock()

	if err := ctrl.RefreshAudioDevices(); err != nil {
		t.Fatalf("RefreshAudioDevices: %v", err)
	}
	snap = ctrl.Snapshot()
	if !snap.HasVirtualAudioChannel {
		t.Fatal("expected HasVirtualAudioChannel=true after refresh")
	}
	if snap.VirtualChannelKind != audio.ChannelMiRemoteV2ch {
		t.Fatalf("VirtualChannelKind = %q, want %q", snap.VirtualChannelKind, audio.ChannelMiRemoteV2ch)
	}
	if snap.PreferredVirtualName != "MiRemoteV 2ch" {
		t.Fatalf("PreferredVirtualName = %q, want MiRemoteV 2ch", snap.PreferredVirtualName)
	}
}

func TestControllerGuidePermissionLifecycleAndCancel(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	bleMock := newMockBLE()
	audioMock := newMockAudio(nil)
	hidMock := newMockHID()
	permsMock := &mockPerms{snap: permissions.Snapshot{
		Bluetooth:       permissions.StatusDenied,
		InputMonitoring: permissions.StatusDenied,
		Accessibility:   permissions.StatusGranted,
		Microphone:      permissions.StatusGranted,
	}}

	guideStarted := make(chan permissions.Kind, 4)
	releaseGuide := make(chan struct{})
	var guideCancelSeen bool
	var mu sync.Mutex

	deps := coreDepsWithMocks(bleMock, audioMock, hidMock, permsMock)
	deps.GuidePermission = func(ctx context.Context, kind permissions.Kind, appName string) (permissions.Status, error) {
		guideStarted <- kind
		if kind == permissions.KindBluetooth {
			<-releaseGuide
			permsMock.mu.Lock()
			permsMock.snap.Bluetooth = permissions.StatusGranted
			permsMock.mu.Unlock()
			return permissions.StatusGranted, nil
		}
		<-ctx.Done()
		mu.Lock()
		guideCancelSeen = true
		mu.Unlock()
		return permissions.StatusDenied, ctx.Err()
	}
	revealErr := errors.New("finder unavailable")
	deps.RevealApp = func() error { return revealErr }

	ctrl := NewControllerWithDeps(cfgPath, deps)
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	// 1. Start Bluetooth guide -> GuidingPermission is set immediately while running.
	ctrl.GuidePermission(permissions.KindBluetooth)
	select {
	case got := <-guideStarted:
		if got != permissions.KindBluetooth {
			t.Fatalf("guide started for %q, want bluetooth", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for GuidePermission to invoke mock")
	}

	snap := ctrl.Snapshot()
	if snap.GuidingPermission == nil || *snap.GuidingPermission != permissions.KindBluetooth {
		t.Fatalf("GuidingPermission = %v, want bluetooth", snap.GuidingPermission)
	}

	// Complete Bluetooth guide -> refreshes permissions, clears GuidingPermission, kicks ReconnectNow.
	close(releaseGuide)
	waitUntil(t, time.Second, func() bool {
		s := ctrl.Snapshot()
		return s.GuidingPermission == nil && s.Permissions.Bluetooth == permissions.StatusGranted
	})
	bleMock.mu.Lock()
	reconn := bleMock.reconnCalls
	bleMock.mu.Unlock()
	if reconn == 0 {
		t.Fatal("expected ble.ReconnectNow() after Bluetooth permission granted")
	}

	// 2. Start InputMonitoring guide & cancel cleanly.
	ctrl.GuidePermission(permissions.KindInputMonitoring)
	select {
	case got := <-guideStarted:
		if got != permissions.KindInputMonitoring {
			t.Fatalf("guide started for %q, want input_monitoring", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for InputMonitoring guide")
	}

	ctrl.CancelPermissionGuide()
	if got := ctrl.Snapshot().GuidingPermission; got != nil {
		t.Fatalf("expected GuidingPermission=nil after CancelPermissionGuide, got %v", *got)
	}
	waitUntil(t, time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return guideCancelSeen
	})

	// 3. RevealAppInFinder surfaces error in Notice, SetNotice updates Notice.
	if err := ctrl.RevealAppInFinder(); !errors.Is(err, revealErr) {
		t.Fatalf("RevealAppInFinder = %v, want %v", err, revealErr)
	}
	if got := ctrl.Snapshot().Notice; got != revealErr.Error() {
		t.Fatalf("Notice = %q, want %q", got, revealErr.Error())
	}
	ctrl.SetNotice("copied!")
	if got := ctrl.Snapshot().Notice; got != "copied!" {
		t.Fatalf("Notice = %q, want copied!", got)
	}
}

func TestCloseDoesNotDeadlockWhileGuideNeedsMainThread(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	bleMock := newMockBLE()
	audioMock := newMockAudio(nil)
	hidMock := newMockHID()
	permsMock := &mockPerms{snap: permissions.Snapshot{
		Bluetooth:       permissions.StatusGranted,
		InputMonitoring: permissions.StatusDenied,
		Accessibility:   permissions.StatusGranted,
		Microphone:      permissions.StatusGranted,
	}}

	guideStarted := make(chan struct{})
	mainThreadFree := make(chan struct{})
	guideReturned := make(chan struct{})

	deps := coreDepsWithMocks(bleMock, audioMock, hidMock, permsMock)
	deps.GuidePermission = func(ctx context.Context, kind permissions.Kind, appName string) (permissions.Status, error) {
		close(guideStarted)
		<-ctx.Done()
		// Simulate permissionflow.Guide's defer mygo.RunOnMain(f.destroy), which
		// blocks until the main thread finishes Close() and returns to the runloop.
		<-mainThreadFree
		close(guideReturned)
		return permissions.StatusDenied, ctx.Err()
	}

	ctrl := NewControllerWithDeps(cfgPath, deps)
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	ctrl.GuidePermission(permissions.KindInputMonitoring)
	select {
	case <-guideStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for GuidePermission to start")
	}

	closeDone := make(chan error, 1)
	start := time.Now()
	go func() {
		closeDone <- ctrl.Close()
	}()

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
		if elapsed := time.Since(start); elapsed >= 300*time.Millisecond {
			t.Fatalf("Close took %v, want < 300ms", elapsed)
		}
	case <-time.After(300 * time.Millisecond):
		close(mainThreadFree)
		t.Fatal("Close deadlocked waiting on GuidePermission needing main thread")
	}

	close(mainThreadFree)
	select {
	case <-guideReturned:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for GuidePermission goroutine to complete after mainThreadFree")
	}

	if _, err := config.LoadFrom(cfgPath); err != nil {
		t.Fatalf("LoadFrom after Close: %v", err)
	}
}

func TestControllerFnTapModeDoesNotBlockBLECallback(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	bleMock := newMockBLE()
	audioMock := newMockAudio(nil)
	hidMock := newMockHID()
	injMock := &mockInjector{tapDelay: 60 * time.Millisecond}
	permsMock := &mockPerms{}

	ctrl := NewControllerWithDeps(cfgPath, Deps{
		BLE:         bleMock,
		Audio:       audioMock,
		HID:         hidMock,
		Input:       injMock,
		Permissions: permsMock,
		Startup:     &mockStartup{state: startup.StateNotRegistered},
	})
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	if err := ctrl.SetVoiceKeyMode(config.VoiceKeyFn); err != nil {
		t.Fatalf("SetVoiceKeyMode: %v", err)
	}
	if err := ctrl.SetVoiceFnTapMode(true); err != nil {
		t.Fatalf("SetVoiceFnTapMode: %v", err)
	}

	start := time.Now()
	bleMock.emitVoiceStart(1)
	if elapsed := time.Since(start); elapsed >= 30*time.Millisecond {
		t.Fatalf("emitVoiceStart blocked for %v while SendModifierTap slept; want async dispatch", elapsed)
	}

	bleMock.emitVoiceStop(1, atvv.StopReasonRemoteTimeout)
	waitUntil(t, time.Second, func() bool {
		injMock.mu.Lock()
		defer injMock.mu.Unlock()
		return len(injMock.tapCalls) == 2
	})
}

func TestControllerCorruptConfigPreservedOnCloseAndBackedUpOnSave(t *testing.T) {
	corruptData := []byte("{invalid json\n")

	// 1. Corrupt config without user mutations must NOT be overwritten on Close().
	cfgPath1 := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath1, corruptData, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	ctrl1 := NewControllerWithDeps(cfgPath1, coreDepsWithMocks(
		newMockBLE(),
		newMockAudio([]audio.DeviceInfo{{ID: 1, UID: "bh2", Name: "BlackHole 2ch", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true}}),
		newMockHID(),
		&mockPerms{},
	))
	if err := ctrl1.Start(); err != nil {
		t.Fatalf("Start(ctrl1): %v", err)
	}
	if err := ctrl1.Close(); err != nil {
		t.Fatalf("Close(ctrl1): %v", err)
	}
	got1, err := os.ReadFile(cfgPath1)
	if err != nil {
		t.Fatalf("ReadFile(cfgPath1): %v", err)
	}
	if string(got1) != string(corruptData) {
		t.Fatalf("corrupt config was overwritten on Close(): got %q, want %q", string(got1), string(corruptData))
	}

	// 2. Explicit user mutation backs up the corrupt file to .corrupt.bak before saving.
	cfgPath2 := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath2, corruptData, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	ctrl2 := NewControllerWithDeps(cfgPath2, coreDepsWithMocks(
		newMockBLE(),
		newMockAudio(nil),
		newMockHID(),
		&mockPerms{},
	))
	if err := ctrl2.Start(); err != nil {
		t.Fatalf("Start(ctrl2): %v", err)
	}
	ctrl2.SetVolumePercent(180)
	if err := ctrl2.Close(); err != nil {
		t.Fatalf("Close(ctrl2): %v", err)
	}

	bakData, err := os.ReadFile(cfgPath2 + ".corrupt.bak")
	if err != nil {
		t.Fatalf("ReadFile(.corrupt.bak): %v", err)
	}
	if string(bakData) != string(corruptData) {
		t.Fatalf("backup content = %q, want %q", string(bakData), string(corruptData))
	}
	loaded, err := config.LoadFrom(cfgPath2)
	if err != nil {
		t.Fatalf("LoadFrom(cfgPath2): %v", err)
	}
	if loaded.OutputVolumePercent != 180 {
		t.Fatalf("OutputVolumePercent = %d, want 180", loaded.OutputVolumePercent)
	}
}

type mockUpdater struct {
	curVer     string
	canSelf    bool
	checkRel   *updater.ReleaseInfo
	checkAvail bool
	checkErr   error
	installErr error
	installed  []updater.ReleaseInfo
	mu         sync.Mutex
}

func (m *mockUpdater) CurrentVersion() string { return m.curVer }
func (m *mockUpdater) CanSelfUpdate() bool    { return m.canSelf }
func (m *mockUpdater) Check(ctx context.Context) (*updater.ReleaseInfo, bool, error) {
	return m.checkRel, m.checkAvail, m.checkErr
}
func (m *mockUpdater) Install(ctx context.Context, rel updater.ReleaseInfo, onProgress func(downloaded, total int64)) error {
	if onProgress != nil {
		onProgress(50, 100)
		onProgress(100, 100)
	}
	m.mu.Lock()
	m.installed = append(m.installed, rel)
	m.mu.Unlock()
	return m.installErr
}

func TestControllerUpdateCheckInstallAndOpenReleasePage(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	upd := &mockUpdater{
		curVer:  "0.1.1",
		canSelf: true,
		checkRel: &updater.ReleaseInfo{
			Version:   "0.1.2",
			TagName:   "v0.1.2",
			HTMLURL:   "https://example.test/releases/v0.1.2",
			AssetName: "XiaomiMic-0.1.2-darwin-arm64.zip",
			AssetURL:  "https://example.test/arm64.zip",
			AssetSize: 100,
		},
		checkAvail: true,
	}

	var openedURL string
	quitCalled := make(chan struct{}, 1)
	deps := coreDepsWithMocks(newMockBLE(), newMockAudio(nil), newMockHID(), &mockPerms{})
	deps.Updater = upd
	deps.OpenURL = func(rawURL string) error {
		openedURL = rawURL
		return nil
	}
	deps.OnRequestQuit = func() {
		select {
		case quitCalled <- struct{}{}:
		default:
		}
	}

	ctrl := NewControllerWithDeps(cfgPath, deps)
	if err := ctrl.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = ctrl.Close() }()

	ctrl.CheckForUpdates(false)
	waitUntil(t, time.Second, func() bool {
		return ctrl.Snapshot().Update.Status == updater.StatusAvailable
	})
	snap := ctrl.Snapshot()
	if snap.Update.Latest == nil || snap.Update.Latest.Version != "0.1.2" {
		t.Fatalf("unexpected update snapshot: %+v", snap.Update)
	}

	if err := ctrl.OpenReleasePage(); err != nil {
		t.Fatalf("OpenReleasePage: %v", err)
	}
	if openedURL != "https://example.test/releases/v0.1.2" {
		t.Fatalf("openedURL = %q, want https://example.test/releases/v0.1.2", openedURL)
	}

	if err := ctrl.InstallUpdate(); err != nil {
		t.Fatalf("InstallUpdate: %v", err)
	}
	select {
	case <-quitCalled:
	case <-time.After(time.Second):
		t.Fatal("expected OnRequestQuit to be called after InstallUpdate succeeds")
	}
	if got := ctrl.Snapshot().Update.Status; got != updater.StatusInstalling {
		t.Fatalf("Update.Status = %q, want installing", got)
	}
}

func coreDepsWithMocks(bleMock *mockBLE, audioMock *mockAudio, hidMock *mockHID, permsMock *mockPerms) Deps {
	return Deps{
		BLE:         bleMock,
		Audio:       audioMock,
		HID:         hidMock,
		Input:       &mockInjector{},
		Permissions: permsMock,
		Startup:     &mockStartup{state: startup.StateNotRegistered},
	}
}
