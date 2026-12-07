package ble

import (
	"errors"
	"fmt"
	"log"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"

	"xiaomi-mic/internal/atvv"
	"xiaomi-mic/internal/config"
)

const (
	defaultScanDuration      = 20 * time.Second
	defaultInitTimeout       = 8 * time.Second
	defaultReconnectBase     = 3 * time.Second
	defaultReconnectMax      = 60 * time.Second
	defaultManualReconnect   = 100 * time.Millisecond
	defaultBatteryPollPeriod = 5 * time.Minute
	defaultJitterFraction    = 0.10
)

var (
	errForeignDeviceRejected = errors.New("ble: foreign product rejected")
	errDeviceNotAdmitted     = errors.New("ble: device not admitted")
	errNotConnected          = errors.New("ble: remote not connected")
)

// Options configures a BLE Manager instance.
type Options struct {
	Transport         Transport
	SavedPeripheralID string
	SavedName         string
	SavedModel        atvv.RemoteModel
	AutoReconnect     bool
	Logger            *log.Logger

	ScanDuration      time.Duration
	InitTimeout       time.Duration
	ReconnectBase     time.Duration
	ReconnectMax      time.Duration
	ManualReconnect   time.Duration
	BatteryPollPeriod time.Duration
	JitterFraction    *float64
	RandFloat64       func() float64
}

// Manager orchestrates CoreBluetooth discovery, ATVV handshake, ADPCM voice streaming,
// battery monitoring, and reconnect backoff for Xiaomi BLE remotes.
type Manager struct {
	mu        sync.Mutex
	transport Transport
	callbacks Callbacks
	logger    *log.Logger

	scanDuration      time.Duration
	initTimeout       time.Duration
	reconnectBase     time.Duration
	reconnectMax      time.Duration
	manualReconnect   time.Duration
	batteryPollPeriod time.Duration
	jitterFraction    float64
	randFloat64       func() float64

	started           bool
	closed            bool
	wantConnection    bool
	wantScanOnly      bool
	autoConnectOnScan bool
	autoReconnect     bool

	savedPeripheralID string
	savedName         string
	savedModel        atvv.RemoteModel

	state DeviceState

	// Per-connection GATT state guarded by mu.
	connGen                uint64
	scanGen                uint64
	initGen                uint64
	reconnectGen           uint64
	reconnectAttempt       int
	atvvServiceFound       bool
	txCharReady            bool
	audioCharReady         bool
	controlCharReady       bool
	audioNotifyEnabled     bool
	controlNotifyEnabled   bool
	batteryLevelCharReady  bool
	batteryStatusCharReady bool
	modelCharReady         bool
	capsSent               bool
	capsReceived           bool
	negotiatedCaps         *atvv.Capabilities

	// Voice stream state guarded by mu.
	deliveryGeneration uint64
	decoder            *atvv.IMAADPCMDecoder
	accumulator        *atvv.FrameAccumulator
	pcmScratch         []int16
	dispatchMu         sync.Mutex
	pcmDispatch        []int16

	// Active timers guarded by mu.
	scanTimer      *time.Timer
	initTimer      *time.Timer
	reconnectTimer *time.Timer
	batteryStopCh  chan struct{}
}

// NewManager creates a Manager bound to the provided Transport and Callbacks.
func NewManager(opts Options, cb Callbacks) *Manager {
	scanDur := opts.ScanDuration
	if scanDur <= 0 {
		scanDur = defaultScanDuration
	}
	initDur := opts.InitTimeout
	if initDur <= 0 {
		initDur = defaultInitTimeout
	}
	recBase := opts.ReconnectBase
	if recBase <= 0 {
		recBase = defaultReconnectBase
	}
	recMax := opts.ReconnectMax
	if recMax <= 0 {
		recMax = defaultReconnectMax
	}
	manualDur := opts.ManualReconnect
	if manualDur <= 0 {
		manualDur = defaultManualReconnect
	}
	batDur := opts.BatteryPollPeriod
	if batDur <= 0 {
		batDur = defaultBatteryPollPeriod
	}
	jitter := defaultJitterFraction
	if opts.JitterFraction != nil {
		jitter = *opts.JitterFraction
		if jitter < 0 {
			jitter = 0
		}
	}
	rng := opts.RandFloat64
	if rng == nil {
		rng = rand.Float64
	}
	model := opts.SavedModel
	if model == "" {
		model = atvv.ModelUnknown
	}

	m := &Manager{
		transport:         opts.Transport,
		callbacks:         cb,
		logger:            opts.Logger,
		scanDuration:      scanDur,
		initTimeout:       initDur,
		reconnectBase:     recBase,
		reconnectMax:      recMax,
		manualReconnect:   manualDur,
		batteryPollPeriod: batDur,
		jitterFraction:    jitter,
		randFloat64:       rng,
		autoReconnect:     opts.AutoReconnect,
		savedPeripheralID: opts.SavedPeripheralID,
		savedName:         opts.SavedName,
		savedModel:        model,
		decoder:           atvv.NewIMAADPCMDecoder(false),
		accumulator:       atvv.NewFrameAccumulator(atvv.DefaultFrameSize),
		state: DeviceState{
			Phase:      PhaseStopped,
			Power:      PowerUnknown,
			Model:      model,
			PowerState: atvv.PowerStateUnknown,
		},
	}

	if m.savedPeripheralID != "" {
		m.state.PeripheralID = m.savedPeripheralID
		m.state.IdentifierHash = config.HashIdentity(m.savedPeripheralID)
		m.state.Name = m.savedName
	}

	if m.transport != nil {
		m.transport.SetCallbacks(TransportCallbacks{
			OnPowerState:                m.handlePowerState,
			OnDiscovered:                m.handleDiscovered,
			OnConnected:                 m.handleConnected,
			OnConnectFailed:             m.handleConnectFailed,
			OnDisconnected:              m.handleDisconnected,
			OnServicesDiscovered:        m.handleServicesDiscovered,
			OnCharacteristicsDiscovered: m.handleCharacteristicsDiscovered,
			OnNotifyStateChanged:        m.handleNotifyStateChanged,
			OnCharacteristicValue:       m.handleCharacteristicValue,
			OnCharacteristicWritten:     m.handleCharacteristicWritten,
		})
	}

	return m
}

// UpdateCallbacks replaces the manager's event callbacks.
func (m *Manager) UpdateCallbacks(cb Callbacks) {
	m.mu.Lock()
	m.callbacks = cb
	m.mu.Unlock()
}

// State returns a thread-safe snapshot of the current DeviceState.
func (m *Manager) State() DeviceState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.Clone()
}

// SetAutoReconnect updates whether automatic reconnect with backoff is enabled.
func (m *Manager) SetAutoReconnect(enabled bool) {
	m.mu.Lock()
	m.autoReconnect = enabled
	if !enabled && m.state.Phase == PhaseWaitingReconnect {
		m.stopReconnectTimerLocked()
		m.state.Phase = PhaseStopped
		snap := m.state.Clone()
		cb := m.callbacks
		m.mu.Unlock()
		if cb.OnStateChange != nil {
			cb.OnStateChange(snap)
		}
		return
	}
	m.mu.Unlock()
}

// SetSavedPeripheral updates the persisted remote identifier/name/model used for Tier 1 discovery.
func (m *Manager) SetSavedPeripheral(id, name string, model atvv.RemoteModel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.savedPeripheralID = id
	m.savedName = name
	if model == "" {
		model = atvv.ModelUnknown
	}
	m.savedModel = model
	if !m.state.Connected && m.state.Phase == PhaseStopped {
		m.state.PeripheralID = id
		if id != "" {
			m.state.IdentifierHash = config.HashIdentity(id)
		} else {
			m.state.IdentifierHash = ""
		}
		m.state.Name = name
		m.state.Model = model
	}
}

// Start initializes the transport and begins 3-tier remote discovery/connection.
func (m *Manager) Start() error {
	if m.transport == nil {
		return errors.New("ble: transport is nil")
	}
	if err := m.transport.Start(); err != nil {
		return err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("ble: manager is closed")
	}
	m.started = true
	m.wantConnection = true
	m.wantScanOnly = false
	m.reconnectAttempt = 0
	power := m.transport.PowerState()
	m.state.Power = power
	m.mu.Unlock()

	m.applyPowerTransition(power, true)
	return nil
}

// Stop stops scanning, disconnects any active remote, cancels timers, and moves to PhaseStopped.
func (m *Manager) Stop() {
	m.mu.Lock()
	m.started = false
	m.wantConnection = false
	m.wantScanOnly = false
	m.autoConnectOnScan = false
	m.stopAllTimersLocked()

	wasScanning := m.state.Phase == PhaseScanning
	activeID := ""
	if m.state.Connected || m.state.Phase == PhaseConnecting || m.state.Phase == PhaseDiscovering || m.state.Phase == PhaseAwaitingCapabilities {
		activeID = m.state.PeripheralID
	}

	var stopGen uint64
	wasStreaming := m.state.Streaming
	if wasStreaming {
		m.state.Streaming = false
		stopGen = m.deliveryGeneration
		m.accumulator.Reset()
	}

	m.connGen++
	m.resetConnectionStateLocked()
	m.state.Connected = false
	m.state.Phase = PhaseStopped
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if wasScanning && m.transport != nil {
		_ = m.transport.StopScan()
	}
	if activeID != "" && m.transport != nil {
		_ = m.transport.Disconnect(activeID)
	}
	if wasStreaming && cb.OnVoiceStop != nil {
		cb.OnVoiceStop(stopGen, StopReasonDisconnected)
	}
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
}

// Close stops the manager and closes the underlying transport.
func (m *Manager) Close() error {
	m.Stop()
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	if m.transport != nil {
		return m.transport.Close()
	}
	return nil
}

// StartScan initiates a 20-second scan window to populate Discovered without auto-connecting.
func (m *Manager) StartScan() error {
	if m.transport == nil {
		return errors.New("ble: transport is nil")
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("ble: manager is closed")
	}
	m.started = true
	m.wantScanOnly = true
	m.autoConnectOnScan = false
	m.state.Discovered = nil
	m.state.LastError = ""

	power := m.transport.PowerState()
	m.state.Power = power
	if power != PowerOn {
		switch power {
		case PowerUnauthorized:
			m.state.Phase = PhaseBluetoothDenied
			m.state.LastError = "bluetooth permission denied"
		case PowerUnsupported:
			m.state.Phase = PhaseStopped
			m.state.LastError = "bluetooth unsupported"
		default:
			m.state.Phase = PhaseWaitingBluetoothPower
		}
		snap := m.state.Clone()
		cb := m.callbacks
		m.mu.Unlock()
		if cb.OnStateChange != nil {
			cb.OnStateChange(snap)
		}
		return nil
	}

	savedID := m.savedPeripheralID
	m.stopReconnectTimerLocked()
	m.startScanTimerLocked()
	m.state.Phase = PhaseScanning
	scanGen := m.scanGen
	m.mu.Unlock()

	connected := m.transport.RetrieveConnectedWithService(atvv.ServiceUUID)
	var saved []PeripheralInfo
	if savedID != "" {
		saved = m.transport.RetrievePeripherals([]string{savedID})
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("ble: manager is closed")
	}
	if m.state.Phase != PhaseScanning || m.scanGen != scanGen {
		m.mu.Unlock()
		return nil
	}

	now := time.Now()
	for _, p := range connected {
		if p.ID == "" || atvv.IsForeignProduct(p.Name) || !m.isAdmittedLocked(p.ID, p.Name) {
			continue
		}
		m.upsertDiscoveredLocked(p, -40, true, now)
	}
	for _, p := range saved {
		if p.ID == "" || atvv.IsForeignProduct(p.Name) || !m.isAdmittedLocked(p.ID, p.Name) {
			continue
		}
		m.upsertDiscoveredLocked(p, -40, false, now)
	}
	m.sortDiscoveredLocked()

	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
	return m.transport.StartScan(nil, false)
}

// StopScan stops an active scan window if scanning.
func (m *Manager) StopScan() error {
	m.mu.Lock()
	wasScanning := m.state.Phase == PhaseScanning
	m.wantScanOnly = false
	m.autoConnectOnScan = false
	m.stopScanTimerLocked()
	if wasScanning {
		if m.state.Connected {
			m.state.Phase = PhaseReady
		} else {
			m.state.Phase = PhaseStopped
		}
	}
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	var err error
	if wasScanning && m.transport != nil {
		err = m.transport.StopScan()
	}
	if wasScanning && cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
	return err
}

// Connect connects to a specific peripheral ID after enforcing the strict admission policy.
func (m *Manager) Connect(peripheralID string) error {
	if m.transport == nil {
		return errors.New("ble: transport is nil")
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("ble: manager is closed")
	}

	name := m.lookupKnownNameLocked(peripheralID)
	if atvv.IsForeignProduct(name) {
		m.mu.Unlock()
		return errForeignDeviceRejected
	}
	if !m.isAdmittedLocked(peripheralID, name) {
		m.mu.Unlock()
		return errDeviceNotAdmitted
	}

	if m.state.Phase == PhaseReady && m.state.PeripheralID == peripheralID && m.state.Connected {
		m.mu.Unlock()
		return nil
	}

	m.started = true
	m.wantConnection = true
	m.wantScanOnly = false
	m.autoConnectOnScan = false
	m.reconnectAttempt = 0
	m.stopAllTimersLocked()

	wasScanning := m.state.Phase == PhaseScanning
	oldID := ""
	if (m.state.Connected || m.state.Phase == PhaseConnecting || m.state.Phase == PhaseDiscovering || m.state.Phase == PhaseAwaitingCapabilities) &&
		m.state.PeripheralID != "" && m.state.PeripheralID != peripheralID {
		oldID = m.state.PeripheralID
	}

	var stopGen uint64
	wasStreaming := m.state.Streaming
	if wasStreaming {
		m.state.Streaming = false
		stopGen = m.deliveryGeneration
		m.accumulator.Reset()
	}

	m.connGen++
	m.resetConnectionStateLocked()
	m.state.Connected = false
	m.state.Phase = PhaseConnecting
	m.state.PeripheralID = peripheralID
	m.state.IdentifierHash = config.HashIdentity(peripheralID)
	if name != "" {
		m.state.Name = name
	}
	m.state.LastError = ""
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if wasStreaming && cb.OnVoiceStop != nil {
		cb.OnVoiceStop(stopGen, StopReasonDisconnected)
	}
	if wasScanning {
		_ = m.transport.StopScan()
	}
	if oldID != "" {
		_ = m.transport.Disconnect(oldID)
	}
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}

	m.logf("connecting to remote hash=%s", snap.IdentifierHash)
	return m.transport.Connect(peripheralID)
}

// Disconnect disconnects the active peripheral without scheduling auto-reconnect.
func (m *Manager) Disconnect() error {
	m.mu.Lock()
	m.wantConnection = false
	m.wantScanOnly = false
	m.autoConnectOnScan = false
	m.stopAllTimersLocked()

	wasScanning := m.state.Phase == PhaseScanning
	activeID := ""
	if m.state.Connected || m.state.Phase == PhaseConnecting || m.state.Phase == PhaseDiscovering || m.state.Phase == PhaseAwaitingCapabilities {
		activeID = m.state.PeripheralID
	}

	var stopGen uint64
	wasStreaming := m.state.Streaming
	if wasStreaming {
		m.state.Streaming = false
		stopGen = m.deliveryGeneration
		m.accumulator.Reset()
	}

	m.resetConnectionStateLocked()
	if activeID != "" {
		m.state.Phase = PhaseDisconnecting
	} else {
		m.state.Phase = PhaseStopped
	}
	m.state.Connected = false
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if wasStreaming && cb.OnVoiceStop != nil {
		cb.OnVoiceStop(stopGen, StopReasonDisconnected)
	}
	if wasScanning && m.transport != nil {
		_ = m.transport.StopScan()
	}
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
	if activeID != "" && m.transport != nil {
		return m.transport.Disconnect(activeID)
	}
	return nil
}

// ForgetDevice clears any saved peripheral identity and disconnects the current remote.
func (m *Manager) ForgetDevice() error {
	m.mu.Lock()
	m.wantConnection = false
	m.wantScanOnly = false
	m.autoConnectOnScan = false
	m.savedPeripheralID = ""
	m.savedName = ""
	m.savedModel = atvv.ModelUnknown
	m.reconnectAttempt = 0
	m.stopAllTimersLocked()

	wasScanning := m.state.Phase == PhaseScanning
	activeID := ""
	if m.state.Connected || m.state.Phase == PhaseConnecting || m.state.Phase == PhaseDiscovering || m.state.Phase == PhaseAwaitingCapabilities {
		activeID = m.state.PeripheralID
	}

	var stopGen uint64
	wasStreaming := m.state.Streaming
	if wasStreaming {
		m.state.Streaming = false
		stopGen = m.deliveryGeneration
		m.accumulator.Reset()
	}

	m.connGen++
	m.resetConnectionStateLocked()
	m.state.Connected = false
	m.state.Phase = PhaseStopped
	m.state.PeripheralID = ""
	m.state.IdentifierHash = ""
	m.state.Name = ""
	m.state.Model = atvv.ModelUnknown
	m.state.ModelRaw = ""
	m.state.BatteryPercent = nil
	m.state.PowerState = atvv.PowerStateUnknown
	m.state.LowNibbleFirst = false
	m.state.LastError = ""
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if wasStreaming && cb.OnVoiceStop != nil {
		cb.OnVoiceStop(stopGen, StopReasonDisconnected)
	}
	if wasScanning && m.transport != nil {
		_ = m.transport.StopScan()
	}
	if activeID != "" && m.transport != nil {
		_ = m.transport.Disconnect(activeID)
	}
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
	return nil
}

// ReconnectNow schedules an immediate reconnect attempt (100ms delay).
func (m *Manager) ReconnectNow() error {
	if m.transport == nil {
		return errors.New("ble: transport is nil")
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("ble: manager is closed")
	}
	m.started = true
	m.wantConnection = true
	m.wantScanOnly = false
	m.reconnectAttempt = 0

	if m.state.Phase == PhaseReady || m.state.Phase == PhaseConnecting ||
		m.state.Phase == PhaseDiscovering || m.state.Phase == PhaseAwaitingCapabilities {
		m.mu.Unlock()
		return nil
	}

	power := m.transport.PowerState()
	m.state.Power = power
	if power != PowerOn {
		m.mu.Unlock()
		m.applyPowerTransition(power, false)
		return nil
	}

	wasScanning := m.state.Phase == PhaseScanning
	m.stopAllTimersLocked()
	m.state.Phase = PhaseWaitingReconnect
	m.state.LastError = ""
	m.scheduleReconnectLocked(m.manualReconnect)
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if wasScanning {
		_ = m.transport.StopScan()
	}
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
	return nil
}

// RefreshBattery triggers an immediate read of GATT Battery Level (2A19) and Status (2BED).
func (m *Manager) RefreshBattery() error {
	if m.transport == nil {
		return errors.New("ble: transport is nil")
	}

	m.mu.Lock()
	if !m.state.Connected || m.state.PeripheralID == "" {
		m.mu.Unlock()
		return errNotConnected
	}
	id := m.state.PeripheralID
	readLevel := m.batteryLevelCharReady
	readStatus := m.batteryStatusCharReady
	m.mu.Unlock()

	var firstErr error
	if readLevel {
		if err := m.transport.ReadCharacteristic(id, atvv.BatteryServiceUUID, atvv.BatteryLevelCharUUID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if readStatus {
		if err := m.transport.ReadCharacteristic(id, atvv.BatteryServiceUUID, atvv.BatteryStatusCharUUID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// NextReconnectDelay computes the exponential backoff duration with ~10% jitter for attempt >= 0.
func (m *Manager) NextReconnectDelay(attempt int) time.Duration {
	return CalculateBackoff(attempt, m.reconnectBase, m.reconnectMax, m.jitterFraction, m.randFloat64())
}

// CalculateBackoff computes base * 2^attempt capped at max, perturbed by +/- jitterFraction using randUnit in [0,1).
func CalculateBackoff(attempt int, base, max time.Duration, jitterFraction float64, randUnit float64) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	if base <= 0 {
		base = defaultReconnectBase
	}
	if max < base {
		max = base
	}

	delay := base
	for i := 0; i < attempt; i++ {
		if delay >= max/2 {
			delay = max
			break
		}
		delay *= 2
	}
	if delay > max {
		delay = max
	}

	if jitterFraction > 0 {
		if randUnit < 0 {
			randUnit = 0
		} else if randUnit > 1 {
			randUnit = 1
		}
		// Map [0, 1] -> [-jitterFraction, +jitterFraction].
		factor := 1.0 + jitterFraction*(2.0*randUnit-1.0)
		jittered := time.Duration(float64(delay) * factor)
		if jittered < 0 {
			jittered = 0
		}
		if jittered > max {
			jittered = max
		}
		delay = jittered
	}
	return delay
}

func (m *Manager) applyPowerTransition(power BluetoothPowerState, forceDiscovery bool) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.state.Power = power
	if !m.started {
		snap := m.state.Clone()
		cb := m.callbacks
		m.mu.Unlock()
		if cb.OnStateChange != nil {
			cb.OnStateChange(snap)
		}
		return
	}

	if power == PowerOn {
		needDiscovery := forceDiscovery ||
			m.state.Phase == PhaseWaitingBluetoothPower ||
			m.state.Phase == PhaseBluetoothDenied ||
			(m.state.Phase == PhaseStopped && (m.wantConnection || m.wantScanOnly))
		wantScanOnly := m.wantScanOnly
		wantConn := m.wantConnection
		m.mu.Unlock()

		if needDiscovery {
			if wantScanOnly {
				_ = m.StartScan()
				return
			}
			if wantConn {
				m.beginDiscovery()
				return
			}
		}
		m.emitStateChange()
		return
	}

	// Power is not On -> tear down active connection / scan.
	wasScanning := m.state.Phase == PhaseScanning
	activeID := ""
	if m.state.Connected || m.state.Phase == PhaseConnecting || m.state.Phase == PhaseDiscovering || m.state.Phase == PhaseAwaitingCapabilities {
		activeID = m.state.PeripheralID
	}

	var stopGen uint64
	wasStreaming := m.state.Streaming
	if wasStreaming {
		m.state.Streaming = false
		stopGen = m.deliveryGeneration
		m.accumulator.Reset()
	}

	m.stopAllTimersLocked()
	m.connGen++
	m.resetConnectionStateLocked()
	m.state.Connected = false

	switch power {
	case PowerUnauthorized:
		m.state.Phase = PhaseBluetoothDenied
		m.state.LastError = "bluetooth permission denied"
	case PowerUnsupported:
		m.state.Phase = PhaseStopped
		m.state.LastError = "bluetooth unsupported"
	default:
		m.state.Phase = PhaseWaitingBluetoothPower
		m.state.LastError = ""
	}
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if wasStreaming && cb.OnVoiceStop != nil {
		cb.OnVoiceStop(stopGen, StopReasonDisconnected)
	}
	if wasScanning && m.transport != nil {
		_ = m.transport.StopScan()
	}
	if activeID != "" && m.transport != nil {
		_ = m.transport.Disconnect(activeID)
	}
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
}

func (m *Manager) beginDiscovery() {
	m.mu.Lock()
	if m.closed || !m.started || !m.wantConnection || m.state.Power != PowerOn {
		m.mu.Unlock()
		return
	}
	if m.state.Phase == PhaseConnecting || m.state.Phase == PhaseDiscovering ||
		m.state.Phase == PhaseAwaitingCapabilities || m.state.Phase == PhaseReady {
		m.mu.Unlock()
		return
	}
	savedID := m.savedPeripheralID
	m.mu.Unlock()

	// Tier 1: Retrieve saved peripheral UUID if present.
	if savedID != "" {
		peripherals := m.transport.RetrievePeripherals([]string{savedID})
		for _, p := range peripherals {
			if p.ID == savedID && !atvv.IsForeignProduct(p.Name) {
				if m.connectDiscoveredCandidate(p.ID, p.Name) {
					return
				}
			}
		}
	}

	// Tier 2: Retrieve already-connected ATVV peripherals.
	connected := m.transport.RetrieveConnectedWithService(atvv.ServiceUUID)
	for _, p := range connected {
		m.mu.Lock()
		admitted := m.isAdmittedLocked(p.ID, p.Name)
		m.mu.Unlock()
		if admitted {
			if m.connectDiscoveredCandidate(p.ID, p.Name) {
				return
			}
		}
	}

	// Tier 3: Scan for peripherals for the 20s scan window.
	m.mu.Lock()
	if m.closed || !m.started || !m.wantConnection || m.state.Power != PowerOn {
		m.mu.Unlock()
		return
	}
	if m.state.Phase == PhaseConnecting || m.state.Phase == PhaseDiscovering ||
		m.state.Phase == PhaseAwaitingCapabilities || m.state.Phase == PhaseReady {
		m.mu.Unlock()
		return
	}
	m.autoConnectOnScan = true
	m.state.Phase = PhaseScanning
	m.state.LastError = ""
	m.startScanTimerLocked()
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
	if err := m.transport.StartScan(nil, false); err != nil {
		m.logf("start scan error: %v", err)
	}
}

func (m *Manager) connectDiscoveredCandidate(id, name string) bool {
	m.mu.Lock()
	if m.closed || !m.started || !m.wantConnection || m.state.Power != PowerOn {
		m.mu.Unlock()
		return false
	}
	if atvv.IsForeignProduct(name) || !m.isAdmittedLocked(id, name) {
		m.mu.Unlock()
		return false
	}
	m.stopAllTimersLocked()
	m.autoConnectOnScan = false
	m.connGen++
	m.resetConnectionStateLocked()
	m.state.Connected = false
	m.state.Phase = PhaseConnecting
	m.state.PeripheralID = id
	m.state.IdentifierHash = config.HashIdentity(id)
	if name != "" {
		m.state.Name = name
	}
	m.state.LastError = ""
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
	m.logf("connecting to admitted remote hash=%s", snap.IdentifierHash)
	if err := m.transport.Connect(id); err != nil {
		m.handleConnectFailed(id, err)
		return false
	}
	return true
}

func (m *Manager) handlePowerState(power BluetoothPowerState) {
	m.applyPowerTransition(power, false)
}

func (m *Manager) handleDiscovered(info PeripheralInfo, rssi int, advertisesATVV bool) {
	m.mu.Lock()
	if m.closed || !m.started {
		m.mu.Unlock()
		return
	}
	if !m.isAdmittedLocked(info.ID, info.Name) {
		m.mu.Unlock()
		return
	}

	now := time.Now()
	hash := config.HashIdentity(info.ID)
	m.upsertDiscoveredLocked(info, rssi, advertisesATVV, now)
	m.sortDiscoveredLocked()

	shouldConnect := false
	if m.state.Phase == PhaseScanning && m.autoConnectOnScan && m.wantConnection {
		if m.savedPeripheralID != "" {
			shouldConnect = info.ID == m.savedPeripheralID
		} else {
			shouldConnect = true
		}
	}

	if shouldConnect {
		m.autoConnectOnScan = false
		m.stopScanTimerLocked()
		m.connGen++
		m.resetConnectionStateLocked()
		m.state.Connected = false
		m.state.Phase = PhaseConnecting
		m.state.PeripheralID = info.ID
		m.state.IdentifierHash = hash
		if info.Name != "" {
			m.state.Name = info.Name
		}
		m.state.LastError = ""
		snap := m.state.Clone()
		cb := m.callbacks
		m.mu.Unlock()

		_ = m.transport.StopScan()
		if cb.OnStateChange != nil {
			cb.OnStateChange(snap)
		}
		m.logf("discovered and connecting to remote hash=%s", hash)
		if err := m.transport.Connect(info.ID); err != nil {
			m.handleConnectFailed(info.ID, err)
		}
		return
	}

	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
}

func (m *Manager) handleConnected(peripheralID, name string) {
	m.mu.Lock()
	if m.closed || !m.started || m.state.PeripheralID != peripheralID ||
		m.state.Phase == PhaseStopped || m.state.Phase == PhaseDisconnecting {
		m.mu.Unlock()
		return
	}
	if atvv.IsForeignProduct(name) {
		m.state.LastError = "foreign product rejected"
		m.connGen++
		m.resetConnectionStateLocked()
		m.state.Connected = false
		m.state.Phase = PhaseStopped
		snap := m.state.Clone()
		cb := m.callbacks
		m.mu.Unlock()
		_ = m.transport.Disconnect(peripheralID)
		if cb.OnStateChange != nil {
			cb.OnStateChange(snap)
		}
		return
	}

	m.state.Connected = true
	m.state.Phase = PhaseDiscovering
	if name != "" {
		m.state.Name = name
	}
	m.state.LastError = ""
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}

	err := m.transport.DiscoverServices(peripheralID, []string{
		atvv.ServiceUUID,
		atvv.BatteryServiceUUID,
		atvv.DeviceInfoServiceUUID,
	})
	if err != nil {
		m.failActiveConnection(peripheralID, fmt.Sprintf("discover services failed: %v", err))
	}
}

func (m *Manager) handleConnectFailed(peripheralID string, err error) {
	m.mu.Lock()
	if m.closed || m.state.PeripheralID != peripheralID || m.state.Phase == PhaseStopped || m.state.Phase == PhaseDisconnecting {
		m.mu.Unlock()
		return
	}
	m.state.Connected = false
	m.connGen++
	m.resetConnectionStateLocked()
	if err != nil {
		m.state.LastError = sanitizeErr(err, peripheralID)
	}
	m.transitionAfterLinkLossLocked()
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
}

func (m *Manager) handleDisconnected(peripheralID string, err error) {
	m.mu.Lock()
	if m.closed || m.state.PeripheralID != peripheralID {
		m.mu.Unlock()
		return
	}
	if m.state.Phase == PhaseStopped {
		m.mu.Unlock()
		return
	}

	var stopGen uint64
	wasStreaming := m.state.Streaming
	if wasStreaming {
		m.state.Streaming = false
		stopGen = m.deliveryGeneration
		m.accumulator.Reset()
	}

	wasDisconnecting := m.state.Phase == PhaseDisconnecting
	m.stopInitTimerLocked()
	m.stopBatteryPollLocked()
	m.connGen++
	m.resetConnectionStateLocked()
	m.state.Connected = false

	if wasDisconnecting || !m.wantConnection || !m.started {
		m.state.Phase = PhaseStopped
	} else {
		if err != nil {
			m.state.LastError = sanitizeErr(err, peripheralID)
		}
		m.transitionAfterLinkLossLocked()
	}
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if wasStreaming && cb.OnVoiceStop != nil {
		cb.OnVoiceStop(stopGen, StopReasonDisconnected)
	}
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
}

func (m *Manager) handleServicesDiscovered(peripheralID string, serviceUUIDs []string, err error) {
	m.mu.Lock()
	if m.closed || !m.started || m.state.PeripheralID != peripheralID || m.state.Phase != PhaseDiscovering {
		m.mu.Unlock()
		return
	}
	if err != nil {
		m.mu.Unlock()
		m.failActiveConnection(peripheralID, fmt.Sprintf("service discovery failed: %s", sanitizeErr(err, peripheralID)))
		return
	}

	var hasATVV, hasBattery, hasDIS bool
	for _, su := range serviceUUIDs {
		switch normalizeUUID(su) {
		case normalizeUUID(atvv.ServiceUUID):
			hasATVV = true
		case normalizeUUID(atvv.BatteryServiceUUID):
			hasBattery = true
		case normalizeUUID(atvv.DeviceInfoServiceUUID):
			hasDIS = true
		}
	}
	if !hasATVV {
		m.mu.Unlock()
		m.failActiveConnection(peripheralID, "ATVV service not found on remote")
		return
	}
	m.atvvServiceFound = true
	m.mu.Unlock()

	if err := m.transport.DiscoverCharacteristics(peripheralID, atvv.ServiceUUID, []string{
		atvv.TransmitCharUUID,
		atvv.AudioCharUUID,
		atvv.ControlCharUUID,
	}); err != nil {
		m.failActiveConnection(peripheralID, fmt.Sprintf("ATVV characteristic discovery failed: %s", sanitizeErr(err, peripheralID)))
		return
	}

	if hasBattery {
		_ = m.transport.DiscoverCharacteristics(peripheralID, atvv.BatteryServiceUUID, []string{
			atvv.BatteryLevelCharUUID,
			atvv.BatteryStatusCharUUID,
		})
	}
	if hasDIS {
		_ = m.transport.DiscoverCharacteristics(peripheralID, atvv.DeviceInfoServiceUUID, []string{
			atvv.ModelNumberCharUUID,
		})
	}
}

func (m *Manager) handleCharacteristicsDiscovered(peripheralID, serviceUUID string, charUUIDs []string, err error) {
	normService := normalizeUUID(serviceUUID)

	m.mu.Lock()
	if m.closed || !m.started || m.state.PeripheralID != peripheralID || !m.state.Connected {
		m.mu.Unlock()
		return
	}
	if err != nil {
		m.mu.Unlock()
		if normService == normalizeUUID(atvv.ServiceUUID) {
			m.failActiveConnection(peripheralID, fmt.Sprintf("ATVV characteristics failed: %s", sanitizeErr(err, peripheralID)))
		}
		return
	}

	switch normService {
	case normalizeUUID(atvv.ServiceUUID):
		for _, cu := range charUUIDs {
			switch normalizeUUID(cu) {
			case normalizeUUID(atvv.TransmitCharUUID):
				m.txCharReady = true
			case normalizeUUID(atvv.AudioCharUUID):
				m.audioCharReady = true
			case normalizeUUID(atvv.ControlCharUUID):
				m.controlCharReady = true
			}
		}
		ready := m.txCharReady && m.audioCharReady && m.controlCharReady
		m.mu.Unlock()
		if !ready {
			m.failActiveConnection(peripheralID, "missing required ATVV characteristics")
			return
		}
		if err := m.transport.SetNotify(peripheralID, atvv.ServiceUUID, atvv.AudioCharUUID, true); err != nil {
			m.failActiveConnection(peripheralID, fmt.Sprintf("subscribe ATVV audio failed: %s", sanitizeErr(err, peripheralID)))
			return
		}
		if err := m.transport.SetNotify(peripheralID, atvv.ServiceUUID, atvv.ControlCharUUID, true); err != nil {
			m.failActiveConnection(peripheralID, fmt.Sprintf("subscribe ATVV control failed: %s", sanitizeErr(err, peripheralID)))
			return
		}

	case normalizeUUID(atvv.BatteryServiceUUID):
		var hasLevel, hasStatus bool
		for _, cu := range charUUIDs {
			switch normalizeUUID(cu) {
			case normalizeUUID(atvv.BatteryLevelCharUUID):
				m.batteryLevelCharReady = true
				hasLevel = true
			case normalizeUUID(atvv.BatteryStatusCharUUID):
				m.batteryStatusCharReady = true
				hasStatus = true
			}
		}
		m.mu.Unlock()
		if hasLevel {
			_ = m.transport.SetNotify(peripheralID, atvv.BatteryServiceUUID, atvv.BatteryLevelCharUUID, true)
			_ = m.transport.ReadCharacteristic(peripheralID, atvv.BatteryServiceUUID, atvv.BatteryLevelCharUUID)
		}
		if hasStatus {
			_ = m.transport.SetNotify(peripheralID, atvv.BatteryServiceUUID, atvv.BatteryStatusCharUUID, true)
			_ = m.transport.ReadCharacteristic(peripheralID, atvv.BatteryServiceUUID, atvv.BatteryStatusCharUUID)
		}

	case normalizeUUID(atvv.DeviceInfoServiceUUID):
		var hasModel bool
		for _, cu := range charUUIDs {
			if normalizeUUID(cu) == normalizeUUID(atvv.ModelNumberCharUUID) {
				m.modelCharReady = true
				hasModel = true
			}
		}
		m.mu.Unlock()
		if hasModel {
			_ = m.transport.ReadCharacteristic(peripheralID, atvv.DeviceInfoServiceUUID, atvv.ModelNumberCharUUID)
		}

	default:
		m.mu.Unlock()
	}
}

func (m *Manager) handleNotifyStateChanged(peripheralID, serviceUUID, charUUID string, enabled bool, err error) {
	normService := normalizeUUID(serviceUUID)
	if normService != normalizeUUID(atvv.ServiceUUID) {
		return
	}

	m.mu.Lock()
	if m.closed || !m.started || m.state.PeripheralID != peripheralID || !m.state.Connected {
		m.mu.Unlock()
		return
	}
	if err != nil {
		m.mu.Unlock()
		m.failActiveConnection(peripheralID, fmt.Sprintf("ATVV notify error: %s", sanitizeErr(err, peripheralID)))
		return
	}

	switch normalizeUUID(charUUID) {
	case normalizeUUID(atvv.AudioCharUUID):
		m.audioNotifyEnabled = enabled
	case normalizeUUID(atvv.ControlCharUUID):
		m.controlNotifyEnabled = enabled
	}

	shouldSendCaps := m.txCharReady && m.audioNotifyEnabled && m.controlNotifyEnabled && !m.capsSent
	if !shouldSendCaps {
		m.mu.Unlock()
		return
	}

	m.capsSent = true
	m.state.Phase = PhaseAwaitingCapabilities
	m.startInitTimerLocked()
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
	if err := m.transport.WriteCharacteristic(peripheralID, atvv.ServiceUUID, atvv.TransmitCharUUID, atvv.GetCapabilitiesV10()); err != nil {
		m.failActiveConnection(peripheralID, fmt.Sprintf("write GET_CAPS failed: %s", sanitizeErr(err, peripheralID)))
	}
}

func (m *Manager) handleCharacteristicValue(peripheralID, serviceUUID, charUUID string, data []byte, err error) {
	if err != nil {
		return
	}

	// Ultra-hot path first: 99%+ of BLE notifications during voice streaming are ATVV audio chunks.
	if uuidMatches(serviceUUID, atvv.ServiceUUID) {
		if uuidMatches(charUUID, atvv.AudioCharUUID) {
			m.handleATVVAudio(peripheralID, data)
			return
		}
		if uuidMatches(charUUID, atvv.ControlCharUUID) {
			m.handleATVVControl(peripheralID, data)
			return
		}
		return
	}

	if uuidMatches(serviceUUID, atvv.BatteryServiceUUID) {
		if uuidMatches(charUUID, atvv.BatteryLevelCharUUID) {
			if len(data) < 1 {
				return
			}
			pct := clampBatteryPercent(int(data[0]))
			m.mu.Lock()
			if m.closed || m.state.PeripheralID != peripheralID {
				m.mu.Unlock()
				return
			}
			m.state.BatteryPercent = &pct
			snap := m.state.Clone()
			cb := m.callbacks
			m.mu.Unlock()
			if cb.OnStateChange != nil {
				cb.OnStateChange(snap)
			}
			return
		}
		if uuidMatches(charUUID, atvv.BatteryStatusCharUUID) {
			status := atvv.DecodeBatteryLevelStatus(data)
			m.mu.Lock()
			if m.closed || m.state.PeripheralID != peripheralID {
				m.mu.Unlock()
				return
			}
			m.state.PowerState = status.PowerState
			if status.HasBatteryLevel {
				pct := clampBatteryPercent(int(status.BatteryLevel))
				m.state.BatteryPercent = &pct
			}
			snap := m.state.Clone()
			cb := m.callbacks
			m.mu.Unlock()
			if cb.OnStateChange != nil {
				cb.OnStateChange(snap)
			}
			return
		}
		return
	}

	if uuidMatches(serviceUUID, atvv.DeviceInfoServiceUUID) && uuidMatches(charUUID, atvv.ModelNumberCharUUID) {
		raw := strings.TrimSpace(strings.TrimRight(string(data), "\x00"))
		model, lowNibble := atvv.ModelFromDIS(raw)
		m.mu.Lock()
		if m.closed || m.state.PeripheralID != peripheralID {
			m.mu.Unlock()
			return
		}
		m.state.ModelRaw = raw
		m.state.Model = model
		m.state.LowNibbleFirst = lowNibble
		m.decoder.LowNibbleFirst = lowNibble
		snap := m.state.Clone()
		cb := m.callbacks
		m.mu.Unlock()
		if cb.OnStateChange != nil {
			cb.OnStateChange(snap)
		}
	}
}

func (m *Manager) handleATVVControl(peripheralID string, data []byte) {
	pkt, err := atvv.ParseControlPacket(data)
	if err != nil {
		m.logf("atvv control parse error: %v", err)
		return
	}

	switch pkt.Kind {
	case atvv.ControlKindCapabilities:
		m.mu.Lock()
		if m.closed || m.state.PeripheralID != peripheralID || !m.state.Connected {
			m.mu.Unlock()
			return
		}
		m.stopInitTimerLocked()
		caps := pkt.Capabilities
		if caps == nil || !caps.SupportsAudio {
			m.mu.Unlock()
			m.failActiveConnection(peripheralID, "remote does not support 16kHz ADPCM audio")
			return
		}
		m.negotiatedCaps = caps
		m.capsReceived = true
		m.accumulator.SetFrameSize(caps.FrameSize)
		m.reconnectAttempt = 0
		m.state.Phase = PhaseReady
		m.state.LastError = ""
		m.startBatteryPollLocked(peripheralID)
		snap := m.state.Clone()
		cb := m.callbacks
		m.mu.Unlock()

		if cb.OnStateChange != nil {
			cb.OnStateChange(snap)
		}
		_ = m.RefreshBattery()

	case atvv.ControlKindRemoteMicOpen:
		m.mu.Lock()
		if m.closed || m.state.PeripheralID != peripheralID || !m.state.Connected {
			m.mu.Unlock()
			return
		}
		version := uint16(0x0100)
		codec := atvv.CodecADPCM16K
		if m.negotiatedCaps != nil {
			version = m.negotiatedCaps.Version
			codec = m.negotiatedCaps.SelectedCodec
		}
		m.mu.Unlock()
		_ = m.transport.WriteCharacteristic(peripheralID, atvv.ServiceUUID, atvv.TransmitCharUUID, atvv.MicrophoneOpen(version, codec))

	case atvv.ControlKindStreamStart:
		m.mu.Lock()
		if m.closed || m.state.PeripheralID != peripheralID || !m.state.Connected {
			m.mu.Unlock()
			return
		}
		var prevStopGen uint64
		wasStreaming := m.state.Streaming
		if wasStreaming {
			prevStopGen = m.deliveryGeneration
		}
		m.deliveryGeneration++
		gen := m.deliveryGeneration
		m.state.Streaming = true
		m.decoder.Reset()
		m.decoder.LowNibbleFirst = m.state.LowNibbleFirst
		m.accumulator.Reset()
		snap := m.state.Clone()
		cb := m.callbacks
		m.mu.Unlock()

		if wasStreaming && cb.OnVoiceStop != nil {
			cb.OnVoiceStop(prevStopGen, atvv.StopReasonRemoteRelease)
		}
		if cb.OnStateChange != nil {
			cb.OnStateChange(snap)
		}
		if cb.OnVoiceStart != nil {
			cb.OnVoiceStart(gen)
		}

	case atvv.ControlKindAudioSync:
		if pkt.AudioSync == nil {
			return
		}
		m.mu.Lock()
		if m.closed || m.state.PeripheralID != peripheralID || !m.state.Connected {
			m.mu.Unlock()
			return
		}
		m.decoder.Sync(pkt.AudioSync.Predictor, pkt.AudioSync.StepIndex)
		m.accumulator.Reset()
		m.mu.Unlock()

	case atvv.ControlKindStreamStop:
		reason := atvv.StopReasonRemoteRelease
		if pkt.StreamStop != nil {
			reason = pkt.StreamStop.Reason
		}
		m.mu.Lock()
		if m.closed || m.state.PeripheralID != peripheralID || !m.state.Streaming {
			m.mu.Unlock()
			return
		}
		m.state.Streaming = false
		gen := m.deliveryGeneration
		m.accumulator.Reset()
		snap := m.state.Clone()
		cb := m.callbacks
		m.mu.Unlock()

		if cb.OnStateChange != nil {
			cb.OnStateChange(snap)
		}
		if cb.OnVoiceStop != nil {
			cb.OnVoiceStop(gen, reason)
		}
	}
}

func (m *Manager) handleATVVAudio(peripheralID string, data []byte) {
	if len(data) == 0 {
		return
	}
	m.dispatchMu.Lock()
	defer m.dispatchMu.Unlock()

	m.mu.Lock()
	if m.closed || m.state.PeripheralID != peripheralID || !m.state.Streaming {
		m.mu.Unlock()
		return
	}
	gen := m.deliveryGeneration
	cb := m.callbacks.OnVoicePCM
	m.accumulator.Append(data)

	// Fast path: check if at least one complete frame is available.
	frame := m.accumulator.TakeFrame()
	if frame == nil {
		m.mu.Unlock()
		return
	}

	// Decode first complete frame directly into reusable dispatch buffer (zero heap allocations).
	m.pcmDispatch = m.decoder.DecodeInto(m.pcmDispatch, frame)
	atvv.SmoothPCMInPlace(m.pcmDispatch)
	firstLen := len(m.pcmDispatch)

	// Rare multi-frame burst path: decode any extra complete frames into a temporary slice.
	var extraFrames [][]int16
	for next := m.accumulator.TakeFrame(); next != nil; next = m.accumulator.TakeFrame() {
		pcm := m.decoder.DecodeInto(m.pcmScratch, next)
		m.pcmScratch = pcm
		atvv.SmoothPCMInPlace(pcm)
		if cb != nil && len(pcm) > 0 {
			cp := make([]int16, len(pcm))
			copy(cp, pcm)
			extraFrames = append(extraFrames, cp)
		}
	}
	m.accumulator.Compact()
	m.mu.Unlock()

	if cb == nil {
		return
	}
	if firstLen > 0 {
		cb(gen, m.pcmDispatch[:firstLen])
	}
	for _, pcm := range extraFrames {
		cb(gen, pcm)
	}
}

func (m *Manager) handleCharacteristicWritten(peripheralID, serviceUUID, charUUID string, err error) {
	if err != nil {
		m.logf("characteristic write error service=%s char=%s err=%s", serviceUUID, charUUID, sanitizeErr(err, peripheralID))
	}
}

func (m *Manager) failActiveConnection(peripheralID, errMsg string) {
	m.mu.Lock()
	if m.closed || m.state.PeripheralID != peripheralID || m.state.Phase == PhaseStopped || m.state.Phase == PhaseDisconnecting {
		m.mu.Unlock()
		return
	}

	var stopGen uint64
	wasStreaming := m.state.Streaming
	if wasStreaming {
		m.state.Streaming = false
		stopGen = m.deliveryGeneration
		m.accumulator.Reset()
	}

	m.stopInitTimerLocked()
	m.stopBatteryPollLocked()
	m.connGen++
	m.resetConnectionStateLocked()
	m.state.Connected = false
	m.state.LastError = errMsg
	m.transitionAfterLinkLossLocked()
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if m.transport != nil {
		_ = m.transport.Disconnect(peripheralID)
	}
	if wasStreaming && cb.OnVoiceStop != nil {
		cb.OnVoiceStop(stopGen, StopReasonDisconnected)
	}
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
}

func (m *Manager) transitionAfterLinkLossLocked() {
	if !m.started || !m.wantConnection || !m.autoReconnect || m.state.Power != PowerOn {
		m.state.Phase = PhaseStopped
		return
	}
	delay := m.NextReconnectDelay(m.reconnectAttempt)
	m.reconnectAttempt++
	m.state.Phase = PhaseWaitingReconnect
	m.scheduleReconnectLocked(delay)
}

func (m *Manager) startScanTimerLocked() {
	m.stopScanTimerLocked()
	m.scanGen++
	gen := m.scanGen
	m.scanTimer = time.AfterFunc(m.scanDuration, func() {
		m.onScanTimeout(gen)
	})
}

func (m *Manager) stopScanTimerLocked() {
	m.scanGen++
	if m.scanTimer != nil {
		m.scanTimer.Stop()
		m.scanTimer = nil
	}
}

func (m *Manager) onScanTimeout(gen uint64) {
	m.mu.Lock()
	if m.closed || gen != m.scanGen || m.state.Phase != PhaseScanning {
		m.mu.Unlock()
		return
	}
	m.scanTimer = nil
	autoConn := m.autoConnectOnScan
	m.autoConnectOnScan = false
	m.wantScanOnly = false

	if autoConn && m.wantConnection && m.autoReconnect && m.state.Power == PowerOn {
		m.transitionAfterLinkLossLocked()
	} else {
		m.state.Phase = PhaseStopped
	}
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()

	if m.transport != nil {
		_ = m.transport.StopScan()
	}
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
}

func (m *Manager) startInitTimerLocked() {
	m.stopInitTimerLocked()
	m.initGen++
	gen := m.initGen
	connGen := m.connGen
	id := m.state.PeripheralID
	m.initTimer = time.AfterFunc(m.initTimeout, func() {
		m.onInitTimeout(gen, connGen, id)
	})
}

func (m *Manager) stopInitTimerLocked() {
	m.initGen++
	if m.initTimer != nil {
		m.initTimer.Stop()
		m.initTimer = nil
	}
}

func (m *Manager) onInitTimeout(gen, connGen uint64, peripheralID string) {
	m.mu.Lock()
	if m.closed || gen != m.initGen || connGen != m.connGen || m.state.Phase != PhaseAwaitingCapabilities {
		m.mu.Unlock()
		return
	}
	m.initTimer = nil
	m.mu.Unlock()

	m.logf("ATVV capabilities timeout hash=%s", config.HashIdentity(peripheralID))
	m.failActiveConnection(peripheralID, "ATVV initialization timed out awaiting capabilities")
}

func (m *Manager) scheduleReconnectLocked(delay time.Duration) {
	m.stopReconnectTimerLocked()
	m.reconnectGen++
	gen := m.reconnectGen
	m.reconnectTimer = time.AfterFunc(delay, func() {
		m.onReconnectTimer(gen)
	})
}

func (m *Manager) stopReconnectTimerLocked() {
	m.reconnectGen++
	if m.reconnectTimer != nil {
		m.reconnectTimer.Stop()
		m.reconnectTimer = nil
	}
}

func (m *Manager) onReconnectTimer(gen uint64) {
	m.mu.Lock()
	if m.closed || gen != m.reconnectGen || m.state.Phase != PhaseWaitingReconnect {
		m.mu.Unlock()
		return
	}
	m.reconnectTimer = nil
	m.mu.Unlock()

	m.beginDiscovery()
}

func (m *Manager) startBatteryPollLocked(peripheralID string) {
	m.stopBatteryPollLocked()
	if m.batteryPollPeriod <= 0 {
		return
	}
	stopCh := make(chan struct{})
	m.batteryStopCh = stopCh
	period := m.batteryPollPeriod
	go func() {
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				m.mu.Lock()
				active := !m.closed && m.state.Connected && m.state.Phase == PhaseReady && m.state.PeripheralID == peripheralID
				m.mu.Unlock()
				if !active {
					return
				}
				_ = m.RefreshBattery()
			}
		}
	}()
}

func (m *Manager) stopBatteryPollLocked() {
	if m.batteryStopCh != nil {
		close(m.batteryStopCh)
		m.batteryStopCh = nil
	}
}

func (m *Manager) stopAllTimersLocked() {
	m.stopScanTimerLocked()
	m.stopInitTimerLocked()
	m.stopReconnectTimerLocked()
	m.stopBatteryPollLocked()
}

func (m *Manager) resetConnectionStateLocked() {
	m.atvvServiceFound = false
	m.txCharReady = false
	m.audioCharReady = false
	m.controlCharReady = false
	m.audioNotifyEnabled = false
	m.controlNotifyEnabled = false
	m.batteryLevelCharReady = false
	m.batteryStatusCharReady = false
	m.modelCharReady = false
	m.capsSent = false
	m.capsReceived = false
	m.negotiatedCaps = nil
}

func (m *Manager) upsertDiscoveredLocked(info PeripheralInfo, rssi int, advertisesATVV bool, now time.Time) {
	name := info.Name
	if name == "" && info.ID == m.savedPeripheralID && m.savedName != "" {
		name = m.savedName
	}
	for i := range m.state.Discovered {
		if m.state.Discovered[i].PeripheralID == info.ID {
			if name != "" {
				m.state.Discovered[i].Name = name
			}
			m.state.Discovered[i].RSSI = rssi
			m.state.Discovered[i].AdvertisesATVV = m.state.Discovered[i].AdvertisesATVV || advertisesATVV
			m.state.Discovered[i].LastSeen = now
			return
		}
	}
	m.state.Discovered = append(m.state.Discovered, DiscoveredDevice{
		PeripheralID:   info.ID,
		IdentifierHash: config.HashIdentity(info.ID),
		Name:           name,
		RSSI:           rssi,
		AdvertisesATVV: advertisesATVV,
		LastSeen:       now,
	})
}

func (m *Manager) sortDiscoveredLocked() {
	sort.SliceStable(m.state.Discovered, func(i, j int) bool {
		if m.state.Discovered[i].AdvertisesATVV != m.state.Discovered[j].AdvertisesATVV {
			return m.state.Discovered[i].AdvertisesATVV
		}
		if m.state.Discovered[i].RSSI != m.state.Discovered[j].RSSI {
			return m.state.Discovered[i].RSSI > m.state.Discovered[j].RSSI
		}
		return m.state.Discovered[i].PeripheralID < m.state.Discovered[j].PeripheralID
	})
}

func (m *Manager) isAdmittedLocked(id, name string) bool {
	if atvv.IsForeignProduct(name) {
		return false
	}
	if m.savedPeripheralID != "" && id == m.savedPeripheralID {
		return true
	}
	return atvv.IsAdoptedAdvertisedName(name)
}

func (m *Manager) lookupKnownNameLocked(id string) string {
	for _, d := range m.state.Discovered {
		if d.PeripheralID == id && d.Name != "" {
			return d.Name
		}
	}
	if id == m.savedPeripheralID && m.savedName != "" {
		return m.savedName
	}
	if id == m.state.PeripheralID && m.state.Name != "" {
		return m.state.Name
	}
	return ""
}

func (m *Manager) emitStateChange() {
	m.mu.Lock()
	snap := m.state.Clone()
	cb := m.callbacks
	m.mu.Unlock()
	if cb.OnStateChange != nil {
		cb.OnStateChange(snap)
	}
}

func (m *Manager) logf(format string, args ...any) {
	if m.logger != nil {
		m.logger.Printf(format, args...)
	}
}

// uuidMatches compares a raw BLE UUID against a canonical uppercase target UUID with zero allocations.
func uuidMatches(raw, canonical string) bool {
	if raw == canonical {
		return true
	}
	u := strings.TrimSpace(raw)
	if strings.EqualFold(u, canonical) {
		return true
	}
	const btBaseSuffix = "-0000-1000-8000-00805F9B34FB"
	if len(u) == 36 && strings.HasPrefix(u, "0000") && strings.EqualFold(u[8:], btBaseSuffix) {
		return strings.EqualFold(u[4:8], canonical)
	}
	return false
}

func normalizeUUID(u string) string {
	u = strings.ToUpper(strings.TrimSpace(u))
	const btBaseSuffix = "-0000-1000-8000-00805F9B34FB"
	if strings.HasSuffix(u, btBaseSuffix) && len(u) == 36 {
		if strings.HasPrefix(u, "0000") {
			return u[4:8]
		}
	}
	return u
}

func clampBatteryPercent(pct int) int {
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func sanitizeErr(err error, peripheralID string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if peripheralID != "" {
		msg = strings.ReplaceAll(msg, peripheralID, config.HashIdentity(peripheralID))
	}
	return msg
}
