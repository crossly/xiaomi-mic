package audio

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"
)

type mockOutputEngine struct {
	mu             sync.Mutex
	selectedID     uint32
	selectedVirt   bool
	monitorEnabled bool
	enqueued       []float32
	queued         int
	flushCount     int
	closed         bool
	autoDrain      bool
}

func (m *mockOutputEngine) SelectDevice(deviceID uint32, isVirtual bool) error {
	m.mu.Lock()
	m.selectedID = deviceID
	m.selectedVirt = isVirtual
	m.mu.Unlock()
	return nil
}

func (m *mockOutputEngine) SetMonitorEnabled(enabled bool) error {
	m.mu.Lock()
	m.monitorEnabled = enabled
	m.mu.Unlock()
	return nil
}

func (m *mockOutputEngine) Enqueue(samples []float32) int {
	m.mu.Lock()
	m.enqueued = append(m.enqueued, samples...)
	if !m.autoDrain {
		m.queued += len(samples)
	}
	m.mu.Unlock()
	return len(samples)
}

func (m *mockOutputEngine) Flush() {
	m.mu.Lock()
	m.queued = 0
	m.flushCount++
	m.mu.Unlock()
}

func (m *mockOutputEngine) Queued() int {
	m.mu.Lock()
	q := m.queued
	m.mu.Unlock()
	return q
}

func (m *mockOutputEngine) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	return nil
}

func (m *mockOutputEngine) snapshotEnqueued() []float32 {
	m.mu.Lock()
	out := make([]float32, len(m.enqueued))
	copy(out, m.enqueued)
	m.mu.Unlock()
	return out
}

func TestVolumeGainAndDBMath(t *testing.T) {
	if got := ClampVolumePercent(-50); got != 0 {
		t.Fatalf("ClampVolumePercent(-50) = %d, want 0", got)
	}
	if got := ClampVolumePercent(2500); got != 1000 {
		t.Fatalf("ClampVolumePercent(2500) = %d, want 1000", got)
	}
	if got := ClampVolumePercent(250); got != 250 {
		t.Fatalf("ClampVolumePercent(250) = %d, want 250", got)
	}

	if got := PercentToDB(0); got != -60.0 {
		t.Fatalf("PercentToDB(0) = %v, want -60", got)
	}
	if got := PercentToDB(100); got != 0.0 {
		t.Fatalf("PercentToDB(100) = %v, want 0", got)
	}
	if got := PercentToDB(1000); math.Abs(got-20.0) > 1e-9 {
		t.Fatalf("PercentToDB(1000) = %v, want 20", got)
	}

	for _, p := range []int{0, 1, 10, 50, 100, 200, 500, 1000} {
		db := PercentToDB(p)
		if got := DBToPercent(db); got != p {
			t.Fatalf("DBToPercent(PercentToDB(%d) = %v) = %d, want %d", p, db, got, p)
		}
	}

	if got := PercentToLinearGain(0); got != 0 {
		t.Fatalf("PercentToLinearGain(0) = %v, want 0", got)
	}
	if got := PercentToLinearGain(100); got != 1.0 {
		t.Fatalf("PercentToLinearGain(100) = %v, want 1", got)
	}
	if got := PercentToLinearGain(1000); got != 10.0 {
		t.Fatalf("PercentToLinearGain(1000) = %v, want 10", got)
	}

	floats, clips := ApplyGainAndClamp([]int16{16384, 32000, -32000}, 2.0)
	if clips != 2 {
		t.Fatalf("expected 2 clips, got %d", clips)
	}
	if math.Abs(float64(floats[0]-1.0)) > 1e-4 || floats[1] != 1.0 || floats[2] != -1.0 {
		t.Fatalf("unexpected ApplyGainAndClamp output: %v", floats)
	}
}

func TestGenerateTestTone(t *testing.T) {
	tone := GenerateTestTone(16000, 440.0, 1.0, 0.15)
	if len(tone) != 16000 {
		t.Fatalf("expected 16000 samples, got %d", len(tone))
	}

	var maxAbs int16
	crossings := 0
	for i, s := range tone {
		a := s
		if a < 0 {
			a = -a
		}
		if a > maxAbs {
			maxAbs = a
		}
		if i > 0 && ((tone[i-1] < 0 && s >= 0) || (tone[i-1] >= 0 && s < 0)) {
			crossings++
		}
	}
	// 0.15 * 32767 = 4915.
	if maxAbs < 4900 || maxAbs > 4920 {
		t.Fatalf("unexpected peak amplitude: %d", maxAbs)
	}
	// 440 Hz over 1s has ~880 half-cycles.
	if crossings < 875 || crossings > 885 {
		t.Fatalf("unexpected zero crossings for 440Hz: %d", crossings)
	}

	def := GenerateTestTone(0, 0, 0, 0)
	if len(def) != 16000 {
		t.Fatalf("expected default 16000 samples, got %d", len(def))
	}
}

func TestComputeLevels(t *testing.T) {
	rms, peak, norm := ComputeLevels(nil)
	if rms != -60 || peak != -60 || norm != 0 {
		t.Fatalf("empty levels = (%v, %v, %v), want (-60, -60, 0)", rms, peak, norm)
	}

	rms, peak, norm = ComputeLevels([]float32{1.0, -1.0, 1.0, -1.0})
	if rms != 0 || peak != 0 || norm != 1 {
		t.Fatalf("full-scale levels = (%v, %v, %v), want (0, 0, 1)", rms, peak, norm)
	}

	rms, peak, norm = ComputeLevels([]float32{0.5, 0.5, 0.5, 0.5})
	if math.Abs(rms-(-6.0205999)) > 1e-4 || math.Abs(peak-(-6.0205999)) > 1e-4 {
		t.Fatalf("half-scale levels = (%v, %v), want ~-6.02", rms, peak)
	}
	if norm <= 0.85 || norm >= 0.95 {
		t.Fatalf("unexpected normalized level for -6dBFS: %v", norm)
	}
}

func TestRingBufferDrainForceStopAndGenerationIsolation(t *testing.T) {
	rb := NewRingBuffer(0)
	if rb.Cap() != DefaultRingCapacity {
		t.Fatalf("expected default capacity %d, got %d", DefaultRingCapacity, rb.Cap())
	}

	small := NewRingBuffer(8)
	small.BeginGeneration(1)
	// Stale generation write is ignored.
	if n := small.Write(99, []float32{1, 2, 3}); n != 0 || small.Len() != 0 {
		t.Fatalf("stale generation write should be ignored")
	}

	// Overrun keeps newest 8 samples.
	small.Write(1, []float32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
	if small.Len() != 8 {
		t.Fatalf("expected Len=8 after overrun, got %d", small.Len())
	}
	dst := make([]float32, 8)
	if n := small.Read(dst); n != 8 {
		t.Fatalf("expected Read=8, got %d", n)
	}
	for i, want := range []float32{3, 4, 5, 6, 7, 8, 9, 10} {
		if dst[i] != want {
			t.Fatalf("overrun sample[%d]=%v, want %v", i, dst[i], want)
		}
	}

	// WaitDrain wakes when consumer empties buffer.
	small.BeginGeneration(2)
	small.Write(2, []float32{0.1, 0.2, 0.3, 0.4})
	go func() {
		time.Sleep(20 * time.Millisecond)
		tmp := make([]float32, 4)
		small.Read(tmp)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := small.WaitDrain(ctx, 2); err != nil {
		t.Fatalf("WaitDrain returned unexpected error: %v", err)
	}

	// WaitDrain times out when stalled.
	small.BeginGeneration(3)
	small.Write(3, []float32{0.1, 0.2})
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer shortCancel()
	if err := small.WaitDrain(shortCtx, 3); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}

	// Flush wakes WaitDrain immediately.
	go func() {
		time.Sleep(15 * time.Millisecond)
		small.Flush()
	}()
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer flushCancel()
	if err := small.WaitDrain(flushCtx, 3); err != nil {
		t.Fatalf("WaitDrain after Flush failed: %v", err)
	}
}

func TestBridgeVoiceDrainForceStopAndTestTone(t *testing.T) {
	eng := &mockOutputEngine{autoDrain: true}
	var unityCalled uint32
	devices := []DeviceInfo{
		{ID: 1, UID: "spk", Name: "MacBook Speakers", OutputChannels: 2},
		{ID: 2, UID: "bh2", Name: "BlackHole 2ch", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true},
		{ID: 3, UID: "vo", Name: "Virtual Out Only", OutputChannels: 2, IsVirtual: true},
	}
	SortOutputDevices(devices)
	if devices[0].UID != "bh2" || devices[1].UID != "vo" || devices[2].UID != "spk" {
		t.Fatalf("unexpected device sort order: %+v", devices)
	}

	bridge := NewBridgeWithOptions(BridgeOptions{
		Engine:            eng,
		ListDevices:       func() ([]DeviceInfo, error) { return devices, nil },
		EnsureUnityVolume: func(id uint32) error { unityCalled = id; return nil },
	})
	defer bridge.Close()

	if err := bridge.SelectDevice("spk"); err != nil {
		t.Fatalf("SelectDevice(spk) failed: %v", err)
	}
	if unityCalled != 0 || eng.selectedID != 1 || eng.selectedVirt {
		t.Fatalf("expected non-virtual device to skip EnsureUnityVolume: unity=%d engID=%d virt=%v", unityCalled, eng.selectedID, eng.selectedVirt)
	}

	if err := bridge.SelectDevice("bh2"); err != nil {
		t.Fatalf("SelectDevice failed: %v", err)
	}
	if unityCalled != 2 || eng.selectedID != 2 || !eng.selectedVirt {
		t.Fatalf("unexpected device selection state: unity=%d engID=%d virt=%v", unityCalled, eng.selectedID, eng.selectedVirt)
	}
	if err := bridge.SetLocalMonitor(true); err != nil || !eng.monitorEnabled {
		t.Fatalf("SetLocalMonitor failed: err=%v monitor=%v", err, eng.monitorEnabled)
	}

	var (
		lvMu   sync.Mutex
		levels []LevelSnapshot
	)
	bridge.OnLevelChange(func(s LevelSnapshot) {
		lvMu.Lock()
		levels = append(levels, s)
		lvMu.Unlock()
	})

	bridge.SetVolumePercent(200)
	bridge.BeginVoiceSession(1)
	if err := bridge.PlayTestTone(); !errors.Is(err, errToneBlockedByVoice) {
		t.Fatalf("expected test tone blocked during voice stream, got %v", err)
	}

	pcm := make([]int16, 320)
	for i := range pcm {
		pcm[i] = 8192 // 0.25 * 2.0 gain = 0.5 float32
	}
	bridge.EnqueueVoicePCM(1, pcm)
	bridge.EndVoiceSessionDrain(1, 500*time.Millisecond)

	enqueued := eng.snapshotEnqueued()
	if len(enqueued) != 320 {
		t.Fatalf("expected 320 drained float samples, got %d", len(enqueued))
	}
	if math.Abs(float64(enqueued[0]-0.5)) > 1e-4 {
		t.Fatalf("expected gained sample ~0.5, got %v", enqueued[0])
	}

	lvMu.Lock()
	if len(levels) < 2 || !levels[0].Active || levels[len(levels)-1].Active {
		lvMu.Unlock()
		t.Fatalf("expected active then inactive level snapshots, got %+v", levels)
	}
	lvMu.Unlock()

	// ForceStop flushes immediately.
	eng.mu.Lock()
	eng.autoDrain = false
	eng.mu.Unlock()
	bridge.BeginVoiceSession(2)
	bridge.EnqueueVoicePCM(2, pcm)
	bridge.ForceStopVoiceSession(2)
	if bridge.RingBuffer().Len() != 0 || eng.Queued() != 0 {
		t.Fatalf("expected ForceStopVoiceSession to flush ring and engine")
	}

	// PlayTestTone starts when idle and is immediately cancelled when voice starts.
	eng.mu.Lock()
	eng.autoDrain = true
	eng.mu.Unlock()
	if err := bridge.PlayTestTone(); err != nil {
		t.Fatalf("PlayTestTone failed: %v", err)
	}
	if !bridge.IsTestTonePlaying() {
		t.Fatalf("expected IsTestTonePlaying=true")
	}
	if err := bridge.PlayTestTone(); !errors.Is(err, errToneAlreadyPlaying) {
		t.Fatalf("expected errToneAlreadyPlaying, got %v", err)
	}

	bridge.BeginVoiceSession(3)
	if bridge.IsTestTonePlaying() {
		t.Fatalf("expected BeginVoiceSession to cancel playing test tone immediately")
	}
	bridge.ForceStopVoiceSession(3)
}

func TestClassifyVirtualChannel(t *testing.T) {
	cases := []struct {
		name          string
		uid           string
		devName       string
		transportType uint32
		inCh          int
		outCh         int
		wantKind      VirtualChannelKind
		wantVirtual   bool
		wantRec       bool
	}{
		{
			name:          "MiRemoteV2ch UID overrides USB transport and SayAll name",
			uid:           "MiRemoteV2ch_UID",
			devName:       "SayAll",
			transportType: TransportTypeUSB,
			inCh:          2,
			outCh:         2,
			wantKind:      ChannelMiRemoteV2ch,
			wantVirtual:   true,
			wantRec:       true,
		},
		{
			name:          "MiRemoteV2ch UID with empty name",
			uid:           "MiRemoteV2ch_UID",
			devName:       "",
			transportType: TransportTypeUSB,
			inCh:          0,
			outCh:         2,
			wantKind:      ChannelMiRemoteV2ch,
			wantVirtual:   true,
			wantRec:       true,
		},
		{
			name:          "MiRemoteV 2ch name duplex",
			uid:           "custom-uid",
			devName:       "MiRemoteV 2ch",
			transportType: TransportTypeUSB,
			inCh:          2,
			outCh:         2,
			wantKind:      ChannelMiRemoteV2ch,
			wantVirtual:   true,
			wantRec:       true,
		},
		{
			name:          "SayAll name duplex without MiRemoteV UID",
			uid:           "sayall-usb",
			devName:       "SayAll",
			transportType: TransportTypeUSB,
			inCh:          2,
			outCh:         2,
			wantKind:      ChannelMiRemoteV2ch,
			wantVirtual:   true,
			wantRec:       true,
		},
		{
			name:          "BlackHole2ch UID exact match",
			uid:           "BlackHole2ch_UID",
			devName:       "BlackHole 2ch",
			transportType: TransportTypeVirtual,
			inCh:          2,
			outCh:         2,
			wantKind:      ChannelBlackHole2ch,
			wantVirtual:   true,
			wantRec:       true,
		},
		{
			name:          "BlackHole name duplex fallback",
			uid:           "bh-custom",
			devName:       "BlackHole 16ch",
			transportType: TransportTypeVirtual,
			inCh:          16,
			outCh:         16,
			wantKind:      ChannelBlackHole2ch,
			wantVirtual:   true,
			wantRec:       true,
		},
		{
			name:          "Other known virtual duplex device",
			uid:           "vbc-1",
			devName:       "VB-Cable",
			transportType: TransportTypeVirtual,
			inCh:          2,
			outCh:         2,
			wantKind:      ChannelOtherVirtual,
			wantVirtual:   true,
			wantRec:       true,
		},
		{
			name:          "Generic virtual transport output-only",
			uid:           "virt-out",
			devName:       "Monitor Output",
			transportType: TransportTypeVirtual,
			inCh:          0,
			outCh:         2,
			wantKind:      ChannelOtherVirtual,
			wantVirtual:   true,
			wantRec:       false,
		},
		{
			name:          "Standard physical speaker",
			uid:           "BuiltInSpeakerDevice",
			devName:       "MacBook Pro Speakers",
			transportType: 0x626c746e, // 'bltn'
			inCh:          0,
			outCh:         2,
			wantKind:      ChannelNone,
			wantVirtual:   false,
			wantRec:       false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, isVirt, isRec := ClassifyVirtualChannel(tc.uid, tc.devName, tc.transportType, tc.inCh, tc.outCh)
			if kind != tc.wantKind || isVirt != tc.wantVirtual || isRec != tc.wantRec {
				t.Fatalf("ClassifyVirtualChannel(%q, %q, %#x, %d, %d) = (%q, %v, %v), want (%q, %v, %v)",
					tc.uid, tc.devName, tc.transportType, tc.inCh, tc.outCh,
					kind, isVirt, isRec, tc.wantKind, tc.wantVirtual, tc.wantRec)
			}
		})
	}
}

func TestSortOutputDevicesPriorityAndFindPreferred(t *testing.T) {
	devices := []DeviceInfo{
		{ID: 1, UID: "spk-z", Name: "Zeta Speakers", OutputChannels: 2},
		{ID: 2, UID: "vo-1", Name: "Virtual Out Only", OutputChannels: 2, IsVirtual: true, ChannelKind: ChannelOtherVirtual},
		{ID: 3, UID: "bh-2", Name: "BlackHole 2ch", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: ChannelBlackHole2ch},
		{ID: 4, UID: "spk-a", Name: "Alpha Speakers", OutputChannels: 2},
		{ID: 5, UID: "vbc", Name: "VB-Cable", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: ChannelOtherVirtual},
		{ID: 6, UID: "mi-2", Name: "SayAll", OutputChannels: 2, InputChannels: 2, TransportType: TransportTypeUSB, IsVirtual: true, IsRecommended: true, ChannelKind: ChannelMiRemoteV2ch},
	}

	// FindPreferredVirtualDevice must return MiRemoteV2ch even before sorting.
	pref := FindPreferredVirtualDevice(devices)
	if pref == nil || pref.UID != "mi-2" || pref.ChannelKind != ChannelMiRemoteV2ch {
		t.Fatalf("expected preferred device mi-2 (MiRemoteV2ch), got %+v", pref)
	}

	SortOutputDevices(devices)
	wantOrder := []string{"mi-2", "bh-2", "vbc", "vo-1", "spk-a", "spk-z"}
	for i, wantUID := range wantOrder {
		if devices[i].UID != wantUID {
			t.Fatalf("devices[%d].UID = %q, want %q (full: %+v)", i, devices[i].UID, wantUID, devices)
		}
	}

	// Fallback when only BlackHole is present.
	onlyBH := []DeviceInfo{
		{ID: 1, UID: "spk-a", Name: "Alpha Speakers", OutputChannels: 2},
		{ID: 2, UID: "vbc", Name: "VB-Cable", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: ChannelOtherVirtual},
		{ID: 3, UID: "bh-2", Name: "BlackHole 2ch", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: ChannelBlackHole2ch},
	}
	prefBH := FindPreferredVirtualDevice(onlyBH)
	if prefBH == nil || prefBH.UID != "bh-2" {
		t.Fatalf("expected bh-2, got %+v", prefBH)
	}

	// Returns nil when no virtual device exists.
	if got := FindPreferredVirtualDevice([]DeviceInfo{{ID: 1, UID: "spk-a", Name: "Speakers", OutputChannels: 2}}); got != nil {
		t.Fatalf("expected nil when no virtual device exists, got %+v", got)
	}
}

func TestBridgeOnDevicesChangeLifecycleAndNoDeadlock(t *testing.T) {
	eng := &mockOutputEngine{autoDrain: true}
	var (
		mu       sync.Mutex
		devs     = []DeviceInfo{{ID: 1, UID: "spk", Name: "Speakers", OutputChannels: 2}}
		trigger  func()
		watchCnt int
		stopCnt  int
	)

	bridge := NewBridgeWithOptions(BridgeOptions{
		Engine: eng,
		ListDevices: func() ([]DeviceInfo, error) {
			mu.Lock()
			defer mu.Unlock()
			cp := make([]DeviceInfo, len(devs))
			copy(cp, devs)
			return cp, nil
		},
		EnsureUnityVolume: func(uint32) error { return nil },
		WatchDevices: func(onChange func()) func() {
			mu.Lock()
			watchCnt++
			trigger = onChange
			mu.Unlock()
			return func() {
				mu.Lock()
				stopCnt++
				mu.Unlock()
			}
		},
	})

	changed := make(chan []DeviceInfo, 2)
	bridge.OnDevicesChange(func() {
		// Calling ListDevices and SelectDevice inside the callback must never deadlock.
		list, err := bridge.ListDevices()
		if err != nil {
			t.Errorf("ListDevices in OnDevicesChange failed: %v", err)
			return
		}
		if len(list) > 0 {
			_ = bridge.SelectDevice(list[0].UID)
		}
		changed <- list
	})

	// Registering another callback reuses the active watcher instead of stacking watchers.
	bridge.OnDevicesChange(func() {
		list, err := bridge.ListDevices()
		if err != nil {
			t.Errorf("ListDevices in OnDevicesChange failed: %v", err)
			return
		}
		if len(list) > 0 {
			_ = bridge.SelectDevice(list[len(list)-1].UID)
		}
		changed <- list
	})

	mu.Lock()
	if watchCnt != 1 || trigger == nil {
		mu.Unlock()
		t.Fatalf("expected 1 active watcher, got watchCnt=%d", watchCnt)
	}
	devs = append(devs, DeviceInfo{ID: 2, UID: "bh2", Name: "BlackHole 2ch", OutputChannels: 2, IsVirtual: true})
	cb := trigger
	mu.Unlock()

	cb()

	select {
	case list := <-changed:
		if len(list) != 2 {
			t.Fatalf("expected 2 devices in callback, got %d", len(list))
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for OnDevicesChange callback")
	}

	if sel := bridge.SelectedDevice(); sel == nil || sel.UID != "bh2" {
		t.Fatalf("expected SelectDevice inside callback to select bh2, got %+v", sel)
	}

	if err := bridge.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	mu.Lock()
	stops := stopCnt
	mu.Unlock()
	if stops != 1 {
		t.Fatalf("expected stopCnt=1 after Bridge.Close, got %d", stops)
	}

	// Triggering after Close must be a no-op.
	cb()
	select {
	case <-changed:
		t.Fatal("did not expect OnDevicesChange callback after Close")
	default:
	}
}

func TestWatchOutputDevicesSmoke(t *testing.T) {
	stop := WatchOutputDevices(func() {})
	if stop == nil {
		t.Fatal("expected non-nil stop func")
	}
	stop()
	// Idempotent stop.
	stop()
}

func TestListOutputDevicesLiveSmoke(t *testing.T) {
	devices, err := ListOutputDevices()
	if err != nil {
		t.Fatalf("ListOutputDevices failed: %v", err)
	}
	seenNonRec := false
	seenNonVirt := false
	for _, d := range devices {
		if d.OutputChannels <= 0 {
			t.Fatalf("expected OutputChannels > 0, got %+v", d)
		}
		if d.IsRecommended {
			if seenNonRec {
				t.Fatalf("recommended devices must be sorted first: %+v", devices)
			}
		} else {
			seenNonRec = true
		}
		if !d.IsVirtual {
			seenNonVirt = true
		} else if seenNonVirt {
			t.Fatalf("virtual devices must appear before physical devices: %+v", devices)
		}
	}
}
