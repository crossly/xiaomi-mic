package ble

import (
	"bytes"
	"encoding/binary"
	"errors"
	"log"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"xiaomi-mic/internal/atvv"
	"xiaomi-mic/internal/config"
)

type writeRecord struct {
	peripheralID string
	serviceUUID  string
	charUUID     string
	data         []byte
}

type mockTransport struct {
	mu                 sync.Mutex
	cb                 TransportCallbacks
	power              BluetoothPowerState
	retrieved          []PeripheralInfo
	connectedATVV      []PeripheralInfo
	connectedByService map[string][]PeripheralInfo
	started            bool
	closed             bool
	scanning           bool
	connectCalls       []string
	disconnectCalls    []string
	discoverSvcCalls   []string
	discoverCharCalls  []string
	notifyCalls        []string
	readCalls          []string
	writes             []writeRecord
}

func newMockTransport(power BluetoothPowerState) *mockTransport {
	return &mockTransport{
		power:              power,
		connectedByService: make(map[string][]PeripheralInfo),
	}
}

func (m *mockTransport) SetCallbacks(cb TransportCallbacks) {
	m.mu.Lock()
	m.cb = cb
	m.mu.Unlock()
}

func (m *mockTransport) callbacks() TransportCallbacks {
	m.mu.Lock()
	cb := m.cb
	m.mu.Unlock()
	return cb
}

func (m *mockTransport) Start() error {
	m.mu.Lock()
	m.started = true
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) PowerState() BluetoothPowerState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.power
}

func (m *mockTransport) SetPowerState(p BluetoothPowerState) {
	m.mu.Lock()
	m.power = p
	cb := m.cb
	m.mu.Unlock()
	if cb.OnPowerState != nil {
		cb.OnPowerState(p)
	}
}

func (m *mockTransport) RetrievePeripherals(ids []string) []PeripheralInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []PeripheralInfo
	for _, p := range m.retrieved {
		for _, id := range ids {
			if p.ID == id {
				out = append(out, p)
			}
		}
	}
	return out
}

func (m *mockTransport) RetrieveConnectedWithService(serviceUUID string) []PeripheralInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	if list, ok := m.connectedByService[serviceUUID]; ok {
		out := make([]PeripheralInfo, len(list))
		copy(out, list)
		return out
	}
	if serviceUUID == atvv.ServiceUUID {
		out := make([]PeripheralInfo, len(m.connectedATVV))
		copy(out, m.connectedATVV)
		return out
	}
	return nil
}

func (m *mockTransport) StartScan(serviceUUIDs []string, allowDuplicates bool) error {
	m.mu.Lock()
	m.scanning = true
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) StopScan() error {
	m.mu.Lock()
	m.scanning = false
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) Connect(peripheralID string) error {
	m.mu.Lock()
	m.connectCalls = append(m.connectCalls, peripheralID)
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) Disconnect(peripheralID string) error {
	m.mu.Lock()
	m.disconnectCalls = append(m.disconnectCalls, peripheralID)
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) DiscoverServices(peripheralID string, serviceUUIDs []string) error {
	m.mu.Lock()
	m.discoverSvcCalls = append(m.discoverSvcCalls, peripheralID)
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) DiscoverCharacteristics(peripheralID string, serviceUUID string, charUUIDs []string) error {
	m.mu.Lock()
	m.discoverCharCalls = append(m.discoverCharCalls, serviceUUID)
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) SetNotify(peripheralID string, serviceUUID string, charUUID string, enabled bool) error {
	m.mu.Lock()
	m.notifyCalls = append(m.notifyCalls, charUUID)
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) ReadCharacteristic(peripheralID string, serviceUUID string, charUUID string) error {
	m.mu.Lock()
	m.readCalls = append(m.readCalls, charUUID)
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) WriteCharacteristic(peripheralID string, serviceUUID string, charUUID string, data []byte) error {
	cp := make([]byte, len(data))
	copy(cp, data)
	m.mu.Lock()
	m.writes = append(m.writes, writeRecord{
		peripheralID: peripheralID,
		serviceUUID:  serviceUUID,
		charUUID:     charUUID,
		data:         cp,
	})
	m.mu.Unlock()
	return nil
}

func (m *mockTransport) snapshotWrites() []writeRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]writeRecord, len(m.writes))
	copy(out, m.writes)
	return out
}

func (m *mockTransport) snapshotConnectCalls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.connectCalls))
	copy(out, m.connectCalls)
	return out
}

func (m *mockTransport) snapshotDisconnectCalls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.disconnectCalls))
	copy(out, m.disconnectCalls)
	return out
}

func (m *mockTransport) snapshotReadCalls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.readCalls))
	copy(out, m.readCalls)
	return out
}

func (m *mockTransport) isScanning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.scanning
}

func completeHandshake(t *testing.T, mt *mockTransport, id, name, disModel string) {
	t.Helper()
	cb := mt.callbacks()
	cb.OnConnected(id, name)
	cb.OnServicesDiscovered(id, []string{
		atvv.ServiceUUID,
		atvv.BatteryServiceUUID,
		atvv.DeviceInfoServiceUUID,
	}, nil)
	cb.OnCharacteristicsDiscovered(id, atvv.ServiceUUID, []string{
		atvv.TransmitCharUUID,
		atvv.AudioCharUUID,
		atvv.ControlCharUUID,
	}, nil)
	cb.OnCharacteristicsDiscovered(id, atvv.BatteryServiceUUID, []string{
		atvv.BatteryLevelCharUUID,
		atvv.BatteryStatusCharUUID,
	}, nil)
	cb.OnCharacteristicsDiscovered(id, atvv.DeviceInfoServiceUUID, []string{
		atvv.ModelNumberCharUUID,
	}, nil)

	cb.OnNotifyStateChanged(id, atvv.ServiceUUID, atvv.AudioCharUUID, true, nil)
	cb.OnNotifyStateChanged(id, atvv.ServiceUUID, atvv.ControlCharUUID, true, nil)

	if disModel != "" {
		cb.OnCharacteristicValue(id, atvv.DeviceInfoServiceUUID, atvv.ModelNumberCharUUID, []byte(disModel), nil)
	}

	// Capabilities 0x0B: v1.0 (0x0100), codec 16kHz (0x02), interaction 0x00, frameSize 120.
	capsPkt := make([]byte, 7)
	capsPkt[0] = 0x0B
	binary.BigEndian.PutUint16(capsPkt[1:3], 0x0100)
	capsPkt[3] = atvv.CodecADPCM16K
	capsPkt[4] = 0x00
	binary.BigEndian.PutUint16(capsPkt[5:7], 120)
	cb.OnCharacteristicValue(id, atvv.ServiceUUID, atvv.ControlCharUUID, capsPkt, nil)
}

func TestAdmissionPolicy(t *testing.T) {
	mt := newMockTransport(PowerOn)
	mgr := NewManager(Options{
		Transport:         mt,
		SavedPeripheralID: "saved-chromecast-id",
	}, Callbacks{})
	defer mgr.Close()

	if err := mgr.StartScan(); err != nil {
		t.Fatalf("StartScan failed: %v", err)
	}
	cb := mt.callbacks()

	// Foreign products must always be rejected, even with ATVV flag or matching saved ID.
	cb.OnDiscovered(PeripheralInfo{ID: "saved-chromecast-id", Name: "Chromecast Remote"}, -45, true)
	cb.OnDiscovered(PeripheralInfo{ID: "g10-id", Name: "Remote G10"}, -50, true)
	cb.OnDiscovered(PeripheralInfo{ID: "unknown-id", Name: "Unknown ATVV Device"}, -55, true)
	cb.OnDiscovered(PeripheralInfo{ID: "empty-name-id", Name: ""}, -60, true)

	if got := mgr.State().Discovered; len(got) != 0 {
		t.Fatalf("expected 0 admitted devices, got %+v", got)
	}

	// Recognized Xiaomi names must be admitted.
	cb.OnDiscovered(PeripheralInfo{ID: "mi-1", Name: "Xiaomi Bluetooth Remote 2"}, -62, false)
	cb.OnDiscovered(PeripheralInfo{ID: "mi-2", Name: "小米蓝牙语音遥控器"}, -50, true)

	got := mgr.State().Discovered
	if len(got) != 2 {
		t.Fatalf("expected 2 admitted devices, got %d", len(got))
	}
	if got[0].PeripheralID != "mi-2" || !got[0].AdvertisesATVV {
		t.Fatalf("expected mi-2 first (ATVV + stronger RSSI), got %+v", got[0])
	}
	if err := mgr.Connect("g10-id"); !errors.Is(err, errDeviceNotAdmitted) {
		t.Fatalf("expected errDeviceNotAdmitted for un-admitted ID, got %v", err)
	}
}

func TestThreeTierDiscovery(t *testing.T) {
	t.Run("tier1_saved_peripheral", func(t *testing.T) {
		mt := newMockTransport(PowerOn)
		mt.retrieved = []PeripheralInfo{{ID: "uuid-saved", Name: "Mi RC"}}
		mgr := NewManager(Options{
			Transport:         mt,
			SavedPeripheralID: "uuid-saved",
		}, Callbacks{})
		defer mgr.Close()

		if err := mgr.Start(); err != nil {
			t.Fatal(err)
		}
		if got := mt.snapshotConnectCalls(); !reflect.DeepEqual(got, []string{"uuid-saved"}) {
			t.Fatalf("expected tier 1 connect to uuid-saved, got %v", got)
		}
		if mgr.State().Phase != PhaseConnecting {
			t.Fatalf("expected PhaseConnecting, got %s", mgr.State().Phase)
		}
	})

	t.Run("tier2_connected_atvv_skips_foreign", func(t *testing.T) {
		mt := newMockTransport(PowerOn)
		mt.connectedATVV = []PeripheralInfo{
			{ID: "uuid-g10", Name: "Remote G10"},
			{ID: "uuid-xiaomi", Name: "Xiaomi Bluetooth Remote 2 Pro"},
		}
		mgr := NewManager(Options{Transport: mt}, Callbacks{})
		defer mgr.Close()

		if err := mgr.Start(); err != nil {
			t.Fatal(err)
		}
		if got := mt.snapshotConnectCalls(); !reflect.DeepEqual(got, []string{"uuid-xiaomi"}) {
			t.Fatalf("expected tier 2 connect to uuid-xiaomi, got %v", got)
		}
	})

	t.Run("tier3_scan_and_autoconnect", func(t *testing.T) {
		mt := newMockTransport(PowerOn)
		mgr := NewManager(Options{Transport: mt}, Callbacks{})
		defer mgr.Close()

		if err := mgr.Start(); err != nil {
			t.Fatal(err)
		}
		if mgr.State().Phase != PhaseScanning || !mt.isScanning() {
			t.Fatalf("expected PhaseScanning and active scan, got phase=%s scanning=%v", mgr.State().Phase, mt.isScanning())
		}

		cb := mt.callbacks()
		cb.OnDiscovered(PeripheralInfo{ID: "uuid-foreign", Name: "Chromecast"}, -40, true)
		if len(mt.snapshotConnectCalls()) != 0 {
			t.Fatalf("foreign device should not trigger connect")
		}

		cb.OnDiscovered(PeripheralInfo{ID: "uuid-arn9", Name: "ARN9"}, -55, true)
		if got := mt.snapshotConnectCalls(); !reflect.DeepEqual(got, []string{"uuid-arn9"}) {
			t.Fatalf("expected tier 3 connect to uuid-arn9, got %v", got)
		}
		if mt.isScanning() {
			t.Fatalf("expected scan to stop on connect")
		}
	})
}

func TestCapabilitiesHandshakeAndARN9Detection(t *testing.T) {
	mt := newMockTransport(PowerOn)
	mt.retrieved = []PeripheralInfo{{ID: "uuid-arn9", Name: "Mi RC"}}
	mgr := NewManager(Options{
		Transport:         mt,
		SavedPeripheralID: "uuid-arn9",
	}, Callbacks{})
	defer mgr.Close()

	if err := mgr.Start(); err != nil {
		t.Fatal(err)
	}
	completeHandshake(t, mt, "uuid-arn9", "Mi RC", "MiRC-ARN9-RC003")

	st := mgr.State()
	if st.Phase != PhaseReady || !st.Connected {
		t.Fatalf("expected PhaseReady & Connected, got phase=%s connected=%v", st.Phase, st.Connected)
	}
	if st.Model != atvv.ModelRC003 {
		t.Fatalf("expected ModelRC003, got %s", st.Model)
	}
	if !st.LowNibbleFirst {
		t.Fatalf("expected LowNibbleFirst=true for ARN9 DIS model")
	}

	writes := mt.snapshotWrites()
	if len(writes) == 0 || !reflect.DeepEqual(writes[0].data, atvv.GetCapabilitiesV10()) {
		t.Fatalf("expected first write to be GetCapabilitiesV10, got %+v", writes)
	}

	// Verify unsupported codec triggers disconnect.
	mt2 := newMockTransport(PowerOn)
	mt2.retrieved = []PeripheralInfo{{ID: "uuid-bad", Name: "Mi RC"}}
	mgr2 := NewManager(Options{
		Transport:         mt2,
		SavedPeripheralID: "uuid-bad",
	}, Callbacks{})
	defer mgr2.Close()
	_ = mgr2.Start()
	cb := mt2.callbacks()
	cb.OnConnected("uuid-bad", "Mi RC")
	cb.OnServicesDiscovered("uuid-bad", []string{atvv.ServiceUUID}, nil)
	cb.OnCharacteristicsDiscovered("uuid-bad", atvv.ServiceUUID, []string{
		atvv.TransmitCharUUID,
		atvv.AudioCharUUID,
		atvv.ControlCharUUID,
	}, nil)
	cb.OnNotifyStateChanged("uuid-bad", atvv.ServiceUUID, atvv.AudioCharUUID, true, nil)
	cb.OnNotifyStateChanged("uuid-bad", atvv.ServiceUUID, atvv.ControlCharUUID, true, nil)
	// 8kHz only (0x01) -> SupportsAudio == false
	cb.OnCharacteristicValue("uuid-bad", atvv.ServiceUUID, atvv.ControlCharUUID, []byte{0x0B, 0x01, 0x00, 0x01, 0x00, 0x00, 120}, nil)

	if mgr2.State().Connected {
		t.Fatalf("expected unsupported remote to be disconnected")
	}
	if len(mt2.snapshotDisconnectCalls()) == 0 {
		t.Fatalf("expected Disconnect call on unsupported capabilities")
	}
}

func TestVoiceStreamLifecycleDecodeSyncAndStops(t *testing.T) {
	mt := newMockTransport(PowerOn)
	mt.retrieved = []PeripheralInfo{{ID: "uuid-rc", Name: "Mi RC"}}

	var (
		mu         sync.Mutex
		starts     []uint64
		pcmEvents  []struct {
			gen     uint64
			samples []int16
		}
		stops []struct {
			gen    uint64
			reason atvv.StopReason
		}
	)

	mgr := NewManager(Options{
		Transport:         mt,
		SavedPeripheralID: "uuid-rc",
	}, Callbacks{
		OnVoiceStart: func(gen uint64) {
			mu.Lock()
			starts = append(starts, gen)
			mu.Unlock()
		},
		OnVoicePCM: func(gen uint64, samples []int16) {
			mu.Lock()
			cp := make([]int16, len(samples))
			copy(cp, samples)
			pcmEvents = append(pcmEvents, struct {
				gen     uint64
				samples []int16
			}{gen: gen, samples: cp})
			mu.Unlock()
		},
		OnVoiceStop: func(gen uint64, reason atvv.StopReason) {
			mu.Lock()
			stops = append(stops, struct {
				gen    uint64
				reason atvv.StopReason
			}{gen: gen, reason: reason})
			mu.Unlock()
		},
	})
	defer mgr.Close()

	_ = mgr.Start()
	completeHandshake(t, mt, "uuid-rc", "Mi RC", "ARN9-RC001")
	cb := mt.callbacks()

	// 0x08 RemoteMicOpen -> should write MicrophoneOpen(0x0100, CodecADPCM16K).
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.ControlCharUUID, []byte{0x08}, nil)
	writes := mt.snapshotWrites()
	lastWrite := writes[len(writes)-1]
	if !reflect.DeepEqual(lastWrite.data, atvv.MicrophoneOpen(0x0100, atvv.CodecADPCM16K)) {
		t.Fatalf("expected MicrophoneOpen write, got %x", lastWrite.data)
	}

	// 0x04 StreamStart -> gen 1.
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.ControlCharUUID, []byte{0x04, 0x00, 0x02, 0x01}, nil)
	if !mgr.State().Streaming {
		t.Fatalf("expected Streaming=true")
	}

	// Send 120 bytes in two chunks (40 + 80) -> should produce 1 frame (240 samples).
	adpcm := make([]byte, 120)
	for i := range adpcm {
		adpcm[i] = byte((i * 7) & 0xFF)
	}
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.AudioCharUUID, adpcm[:40], nil)
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.AudioCharUUID, adpcm[40:], nil)

	// Send partial 15 bytes then 0x0A AudioSync -> partial bytes must be discarded and decoder synced.
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.AudioCharUUID, adpcm[:15], nil)
	syncPkt := make([]byte, 7)
	syncPkt[0] = 0x0A
	binary.BigEndian.PutUint16(syncPkt[4:6], uint16(int16(1234)))
	syncPkt[6] = 20
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.ControlCharUUID, syncPkt, nil)

	// Next full 120 bytes should decode cleanly from synced state.
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.AudioCharUUID, adpcm, nil)

	// Verify expected reference decode with ARN9 lowNibbleFirst=true.
	refDec := atvv.NewIMAADPCMDecoder(true)
	expectedFirst := atvv.SmoothPCM(refDec.Decode(adpcm))
	refDec.Sync(1234, 20)
	expectedSecond := atvv.SmoothPCM(refDec.Decode(adpcm))

	// 0x00 remote release.
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.ControlCharUUID, []byte{0x00, 0x00}, nil)

	// Second session: remote timeout (0x00, 0x08).
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.ControlCharUUID, []byte{0x04, 0x00, 0x02, 0x02}, nil)
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.ControlCharUUID, []byte{0x00, 0x08}, nil)

	// Third session: unexpected disconnect mid-stream.
	cb.OnCharacteristicValue("uuid-rc", atvv.ServiceUUID, atvv.ControlCharUUID, []byte{0x04, 0x00, 0x02, 0x03}, nil)
	cb.OnDisconnected("uuid-rc", errors.New("connection lost"))

	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(starts, []uint64{1, 2, 3}) {
		t.Fatalf("unexpected voice starts: %v", starts)
	}
	if len(pcmEvents) != 2 {
		t.Fatalf("expected 2 PCM frames emitted, got %d", len(pcmEvents))
	}
	if pcmEvents[0].gen != 1 || !reflect.DeepEqual(pcmEvents[0].samples, expectedFirst) {
		t.Fatalf("first decoded PCM mismatch (ARN9 low-nibble-first)")
	}
	if pcmEvents[1].gen != 1 || !reflect.DeepEqual(pcmEvents[1].samples, expectedSecond) {
		t.Fatalf("second decoded PCM mismatch after 0x0A sync")
	}
	if len(stops) != 3 ||
		stops[0].gen != 1 || stops[0].reason != atvv.StopReasonRemoteRelease ||
		stops[1].gen != 2 || stops[1].reason != atvv.StopReasonRemoteTimeout ||
		stops[2].gen != 3 || stops[2].reason != StopReasonDisconnected {
		t.Fatalf("unexpected voice stops: %+v", stops)
	}
}

func TestInitTimeout8s(t *testing.T) {
	mt := newMockTransport(PowerOn)
	mt.retrieved = []PeripheralInfo{{ID: "uuid-hang", Name: "Mi RC"}}

	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)

	mgr := NewManager(Options{
		Transport:         mt,
		SavedPeripheralID: "uuid-hang",
		AutoReconnect:     true,
		InitTimeout:       35 * time.Millisecond,
		ReconnectBase:     500 * time.Millisecond,
		Logger:            logger,
	}, Callbacks{})
	defer mgr.Close()

	// Verify default InitTimeout is 8s using a separate mock transport so mt callbacks stay bound to mgr.
	defMgr := NewManager(Options{Transport: newMockTransport(PowerOn)}, Callbacks{})
	if defMgr.initTimeout != 8*time.Second {
		t.Fatalf("expected default initTimeout=8s, got %s", defMgr.initTimeout)
	}

	_ = mgr.Start()
	cb := mt.callbacks()
	cb.OnConnected("uuid-hang", "Mi RC")
	cb.OnServicesDiscovered("uuid-hang", []string{atvv.ServiceUUID}, nil)
	cb.OnCharacteristicsDiscovered("uuid-hang", atvv.ServiceUUID, []string{
		atvv.TransmitCharUUID,
		atvv.AudioCharUUID,
		atvv.ControlCharUUID,
	}, nil)
	cb.OnNotifyStateChanged("uuid-hang", atvv.ServiceUUID, atvv.AudioCharUUID, true, nil)
	cb.OnNotifyStateChanged("uuid-hang", atvv.ServiceUUID, atvv.ControlCharUUID, true, nil)

	if mgr.State().Phase != PhaseAwaitingCapabilities {
		t.Fatalf("expected PhaseAwaitingCapabilities, got %s", mgr.State().Phase)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if mgr.State().Phase == PhaseWaitingReconnect {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	st := mgr.State()
	if st.Phase != PhaseWaitingReconnect {
		t.Fatalf("expected PhaseWaitingReconnect after init timeout, got %s", st.Phase)
	}
	if len(mt.snapshotDisconnectCalls()) == 0 {
		t.Fatalf("expected Disconnect call on init timeout")
	}
	if !strings.Contains(st.LastError, "timed out") {
		t.Fatalf("expected timeout LastError, got %q", st.LastError)
	}

	// Privacy: raw peripheral ID must NEVER appear in logs or LastError.
	if strings.Contains(logBuf.String(), "uuid-hang") || strings.Contains(st.LastError, "uuid-hang") {
		t.Fatalf("raw peripheral ID leaked in logs or LastError")
	}
	if !strings.Contains(logBuf.String(), config.HashIdentity("uuid-hang")) {
		t.Fatalf("expected hashed identity in logs, got %q", logBuf.String())
	}
}

func TestBatteryLevelAndStatusUpdates(t *testing.T) {
	mt := newMockTransport(PowerOn)
	mt.retrieved = []PeripheralInfo{{ID: "uuid-bat", Name: "Mi RC"}}
	mgr := NewManager(Options{
		Transport:         mt,
		SavedPeripheralID: "uuid-bat",
	}, Callbacks{})
	defer mgr.Close()

	_ = mgr.Start()
	completeHandshake(t, mt, "uuid-bat", "Mi RC", "RC003")

	cb := mt.callbacks()
	cb.OnCharacteristicValue("uuid-bat", atvv.BatteryServiceUUID, atvv.BatteryLevelCharUUID, []byte{82}, nil)
	st := mgr.State()
	if st.BatteryPercent == nil || *st.BatteryPercent != 82 {
		t.Fatalf("expected BatteryPercent=82, got %v", st.BatteryPercent)
	}

	// 2BED BatteryLevelStatus: flags=0x02 (level present), powerState=charging (bit0=1, chargeState=01 -> 0x0021), level=95.
	statusPayload := []byte{0x02, 0x21, 0x00, 95}
	cb.OnCharacteristicValue("uuid-bat", atvv.BatteryServiceUUID, atvv.BatteryStatusCharUUID, statusPayload, nil)
	st = mgr.State()
	if st.PowerState != atvv.PowerStateCharging {
		t.Fatalf("expected PowerStateCharging, got %s", st.PowerState)
	}
	if st.BatteryPercent == nil || *st.BatteryPercent != 95 {
		t.Fatalf("expected BatteryPercent=95 from 2BED, got %v", st.BatteryPercent)
	}

	beforeReads := len(mt.snapshotReadCalls())
	if err := mgr.RefreshBattery(); err != nil {
		t.Fatalf("RefreshBattery failed: %v", err)
	}
	afterReads := len(mt.snapshotReadCalls())
	if afterReads-beforeReads != 2 {
		t.Fatalf("expected 2 battery characteristic reads, got %d", afterReads-beforeReads)
	}
}

func TestReconnectBackoffAndManualReconnect(t *testing.T) {
	// Verify deterministic backoff curve: 3s, 6s, 12s, 24s, 48s, 60s (cap) with +/-10% jitter.
	if got := CalculateBackoff(0, 3*time.Second, 60*time.Second, 0.10, 0.0); got != 2700*time.Millisecond {
		t.Fatalf("attempt 0 min jitter: got %v, want 2.7s", got)
	}
	if got := CalculateBackoff(0, 3*time.Second, 60*time.Second, 0.10, 1.0); got != 3300*time.Millisecond {
		t.Fatalf("attempt 0 max jitter: got %v, want 3.3s", got)
	}
	if got := CalculateBackoff(1, 3*time.Second, 60*time.Second, 0.10, 0.5); got != 6*time.Second {
		t.Fatalf("attempt 1 mid jitter: got %v, want 6s", got)
	}
	if got := CalculateBackoff(4, 3*time.Second, 60*time.Second, 0.10, 0.5); got != 48*time.Second {
		t.Fatalf("attempt 4 mid jitter: got %v, want 48s", got)
	}
	if got := CalculateBackoff(10, 3*time.Second, 60*time.Second, 0.10, 1.0); got != 60*time.Second {
		t.Fatalf("attempt 10 cap: got %v, want 60s", got)
	}

	// Verify ReconnectNow() uses short delay (~100ms) and reconnects.
	mt := newMockTransport(PowerOn)
	mt.retrieved = []PeripheralInfo{{ID: "uuid-rec", Name: "Mi RC"}}
	mgr := NewManager(Options{
		Transport:         mt,
		SavedPeripheralID: "uuid-rec",
		AutoReconnect:     true,
		ManualReconnect:   25 * time.Millisecond,
	}, Callbacks{})
	defer mgr.Close()

	defMgr := NewManager(Options{Transport: newMockTransport(PowerOn)}, Callbacks{})
	if defMgr.manualReconnect != 100*time.Millisecond {
		t.Fatalf("expected default manualReconnect=100ms, got %s", defMgr.manualReconnect)
	}

	if err := mgr.ReconnectNow(); err != nil {
		t.Fatalf("ReconnectNow failed: %v", err)
	}
	if mgr.State().Phase != PhaseWaitingReconnect {
		t.Fatalf("expected PhaseWaitingReconnect immediately, got %s", mgr.State().Phase)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if len(mt.snapshotConnectCalls()) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(mt.snapshotConnectCalls()) != 1 {
		t.Fatalf("expected ReconnectNow to trigger connect, got %v", mt.snapshotConnectCalls())
	}
}

func TestPowerStateTransitionsAndForgetDevice(t *testing.T) {
	mt := newMockTransport(PowerOff)
	mt.retrieved = []PeripheralInfo{{ID: "uuid-pwr", Name: "Mi RC"}}
	mgr := NewManager(Options{
		Transport:         mt,
		SavedPeripheralID: "uuid-pwr",
	}, Callbacks{})
	defer mgr.Close()

	if err := mgr.Start(); err != nil {
		t.Fatal(err)
	}
	if mgr.State().Phase != PhaseWaitingBluetoothPower {
		t.Fatalf("expected PhaseWaitingBluetoothPower, got %s", mgr.State().Phase)
	}

	mt.SetPowerState(PowerUnauthorized)
	if mgr.State().Phase != PhaseBluetoothDenied {
		t.Fatalf("expected PhaseBluetoothDenied, got %s", mgr.State().Phase)
	}

	mt.SetPowerState(PowerOn)
	if mgr.State().Phase != PhaseConnecting {
		t.Fatalf("expected PhaseConnecting once power turns on, got %s", mgr.State().Phase)
	}

	completeHandshake(t, mt, "uuid-pwr", "Mi RC", "RC003")
	if mgr.State().Phase != PhaseReady {
		t.Fatalf("expected PhaseReady, got %s", mgr.State().Phase)
	}

	if err := mgr.ForgetDevice(); err != nil {
		t.Fatalf("ForgetDevice failed: %v", err)
	}
	st := mgr.State()
	if st.Phase != PhaseStopped || st.Connected || st.PeripheralID != "" || st.IdentifierHash != "" {
		t.Fatalf("expected cleared state after ForgetDevice, got %+v", st)
	}
}

func TestStartScanSurfacesAlreadySystemConnectedRemote(t *testing.T) {
	mt := newMockTransport(PowerOn)
	mt.connectedByService[atvv.ServiceUUID] = []PeripheralInfo{
		{ID: "uuid-sys-paired", Name: "Xiaomi Bluetooth Remote 2 Pro"},
		{ID: "uuid-foreign", Name: "Chromecast Remote"},
	}

	mgr := NewManager(Options{
		Transport:         mt,
		SavedPeripheralID: "uuid-sys-paired",
	}, Callbacks{})
	defer mgr.Close()

	if err := mgr.ForgetDevice(); err != nil {
		t.Fatalf("ForgetDevice failed: %v", err)
	}

	if err := mgr.StartScan(); err != nil {
		t.Fatalf("StartScan failed: %v", err)
	}

	discovered := mgr.State().Discovered
	if len(discovered) != 1 {
		t.Fatalf("expected 1 admitted system-connected remote in Discovered, got %+v", discovered)
	}
	if discovered[0].PeripheralID != "uuid-sys-paired" ||
		discovered[0].Name != "Xiaomi Bluetooth Remote 2 Pro" ||
		!discovered[0].AdvertisesATVV {
		t.Fatalf("unexpected discovered device: %+v", discovered[0])
	}

	if err := mgr.Connect(discovered[0].PeripheralID); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	completeHandshake(t, mt, "uuid-sys-paired", "Xiaomi Bluetooth Remote 2 Pro", "RC003")

	st := mgr.State()
	if st.Phase != PhaseReady || !st.Connected {
		t.Fatalf("expected PhaseReady & Connected, got phase=%s connected=%v", st.Phase, st.Connected)
	}
}
