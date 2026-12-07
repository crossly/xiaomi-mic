package ble

import (
	"time"

	"xiaomi-mic/internal/atvv"
)

// Phase represents the lifecycle state of the BLE Xiaomi remote manager.
type Phase string

const (
	PhaseStopped               Phase = "stopped"
	PhaseWaitingBluetoothPower Phase = "waiting_bluetooth_power"
	PhaseBluetoothDenied       Phase = "bluetooth_denied"
	PhaseScanning              Phase = "scanning"
	PhaseConnecting            Phase = "connecting"
	PhaseDiscovering           Phase = "discovering"
	PhaseAwaitingCapabilities  Phase = "awaiting_capabilities"
	PhaseReady                 Phase = "ready"
	PhaseWaitingReconnect      Phase = "waiting_reconnect"
	PhaseDisconnecting         Phase = "disconnecting"
)

// BluetoothPowerState mirrors macOS CoreBluetooth CBManagerState values.
type BluetoothPowerState string

const (
	PowerUnknown      BluetoothPowerState = "unknown"
	PowerResetting    BluetoothPowerState = "resetting"
	PowerUnsupported  BluetoothPowerState = "unsupported"
	PowerUnauthorized BluetoothPowerState = "unauthorized"
	PowerOff          BluetoothPowerState = "off"
	PowerOn           BluetoothPowerState = "on"
)

// StopReasonDisconnected is emitted on OnVoiceStop when the BLE connection drops mid-stream.
const StopReasonDisconnected atvv.StopReason = "disconnected"

// DiscoveredDevice describes an admitted BLE remote discovered during scanning.
// PeripheralID must never be logged; use IdentifierHash for diagnostics.
type DiscoveredDevice struct {
	PeripheralID   string    `json:"peripheralId"`
	IdentifierHash string    `json:"identifierHash"`
	Name           string    `json:"name"`
	RSSI           int       `json:"rssi"`
	AdvertisesATVV bool      `json:"advertisesAtvv"`
	LastSeen       time.Time `json:"lastSeen"`
}

// DeviceState is a snapshot of the BLE manager's current state.
type DeviceState struct {
	Phase          Phase               `json:"phase"`
	Power          BluetoothPowerState `json:"power"`
	Connected      bool                `json:"connected"`
	Streaming      bool                `json:"streaming"`
	Model          atvv.RemoteModel    `json:"model"`
	ModelRaw       string              `json:"modelRaw,omitempty"`
	Name           string              `json:"name,omitempty"`
	PeripheralID   string              `json:"peripheralId,omitempty"`
	IdentifierHash string              `json:"identifierHash,omitempty"`
	BatteryPercent *int                `json:"batteryPercent,omitempty"`
	PowerState     atvv.PowerState     `json:"powerState"`
	LowNibbleFirst bool                `json:"lowNibbleFirst"`
	LastError      string              `json:"lastError,omitempty"`
	Discovered     []DiscoveredDevice  `json:"discovered,omitempty"`
}

// Clone returns a deep copy of DeviceState safe for concurrent callers.
func (s DeviceState) Clone() DeviceState {
	out := s
	if s.BatteryPercent != nil {
		v := *s.BatteryPercent
		out.BatteryPercent = &v
	}
	if len(s.Discovered) > 0 {
		out.Discovered = make([]DiscoveredDevice, len(s.Discovered))
		copy(out.Discovered, s.Discovered)
	}
	return out
}

// Callbacks receives state transitions and decoded 16kHz PCM voice stream events from Manager.
type Callbacks struct {
	OnStateChange func(DeviceState)
	OnVoiceStart  func(gen uint64)
	OnVoicePCM    func(gen uint64, samples []int16)
	OnVoiceStop   func(gen uint64, reason atvv.StopReason)
}

// PeripheralInfo identifies a CoreBluetooth peripheral retrieved or discovered by the transport.
type PeripheralInfo struct {
	ID   string
	Name string
}

// TransportCallbacks receives asynchronous events from a BLE Transport implementation.
type TransportCallbacks struct {
	OnPowerState               func(state BluetoothPowerState)
	OnDiscovered               func(info PeripheralInfo, rssi int, advertisesATVV bool)
	OnConnected                func(peripheralID string, name string)
	OnConnectFailed            func(peripheralID string, err error)
	OnDisconnected             func(peripheralID string, err error)
	OnServicesDiscovered       func(peripheralID string, serviceUUIDs []string, err error)
	OnCharacteristicsDiscovered func(peripheralID string, serviceUUID string, charUUIDs []string, err error)
	OnNotifyStateChanged       func(peripheralID string, serviceUUID string, charUUID string, enabled bool, err error)
	OnCharacteristicValue      func(peripheralID string, serviceUUID string, charUUID string, data []byte, err error)
	OnCharacteristicWritten    func(peripheralID string, serviceUUID string, charUUID string, err error)
}

// Transport abstracts the underlying BLE central adapter (CoreBluetooth on macOS, mock in tests).
type Transport interface {
	SetCallbacks(cb TransportCallbacks)
	Start() error
	Close() error
	PowerState() BluetoothPowerState
	RetrievePeripherals(ids []string) []PeripheralInfo
	RetrieveConnectedWithService(serviceUUID string) []PeripheralInfo
	StartScan(serviceUUIDs []string, allowDuplicates bool) error
	StopScan() error
	Connect(peripheralID string) error
	Disconnect(peripheralID string) error
	DiscoverServices(peripheralID string, serviceUUIDs []string) error
	DiscoverCharacteristics(peripheralID string, serviceUUID string, charUUIDs []string) error
	SetNotify(peripheralID string, serviceUUID string, charUUID string, enabled bool) error
	ReadCharacteristic(peripheralID string, serviceUUID string, charUUID string) error
	WriteCharacteristic(peripheralID string, serviceUUID string, charUUID string, data []byte) error
}
