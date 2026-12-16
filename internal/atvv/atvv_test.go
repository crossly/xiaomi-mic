package atvv

import (
	"bytes"
	"slices"
	"testing"
)

func TestCommands(t *testing.T) {
	if got := GetCapabilitiesV10(); !bytes.Equal(got, []byte{0x0A, 0x01, 0x00, 0x00, 0x03, 0x03}) {
		t.Fatalf("GetCapabilitiesV10() = % X", got)
	}
	if got := MicrophoneOpen(0x0100, CodecADPCM16K); !bytes.Equal(got, []byte{0x0C, 0x00}) {
		t.Fatalf("MicrophoneOpen(v1.0) = % X", got)
	}
	if got := MicrophoneOpen(0x0004, CodecADPCM16K); !bytes.Equal(got, []byte{0x0C, 0x00, 0x02}) {
		t.Fatalf("MicrophoneOpen(v0.4) = % X", got)
	}
	if got := MicrophoneClose(0x0100, 0x07); !bytes.Equal(got, []byte{0x0D, 0x07}) {
		t.Fatalf("MicrophoneClose(v1.0) = % X", got)
	}
	if got := MicrophoneClose(0x0004, 0x07); !bytes.Equal(got, []byte{0x0D}) {
		t.Fatalf("MicrophoneClose(v0.4) = % X", got)
	}
	if got := MicrophoneExtend(0x0100, 0x05); !bytes.Equal(got, []byte{0x0E, 0x05}) {
		t.Fatalf("MicrophoneExtend(v1.0) = % X", got)
	}
	if got := MicrophoneExtend(0x0004, 0x05); got != nil {
		t.Fatalf("MicrophoneExtend(v0.4) = % X, want nil", got)
	}
}

func TestParseControlPacket(t *testing.T) {
	// Capabilities 0x0B
	pkt, err := ParseControlPacket([]byte{0x0B, 0x01, 0x00, 0x02, 0x03, 0x00, 0x78})
	if err != nil {
		t.Fatalf("ParseControlPacket(caps) error: %v", err)
	}
	if pkt.Kind != ControlKindCapabilities || pkt.Capabilities == nil {
		t.Fatalf("unexpected caps packet: %+v", pkt)
	}
	c := pkt.Capabilities
	if c.Version != 0x0100 || c.Codecs != 0x02 || c.Interaction != 0x03 ||
		c.FrameSize != 120 || c.SelectedCodec != 0x02 || c.SampleRate != 16000 || !c.SupportsAudio {
		t.Fatalf("unexpected capabilities: %+v", c)
	}

	// Capabilities with FrameSize 0 defaults to 120 and 8kHz codec falls back to SupportsAudio=false
	pkt8k, err := ParseControlPacket([]byte{0x0B, 0x00, 0x04, 0x01, 0x01, 0x00, 0x00})
	if err != nil {
		t.Fatalf("ParseControlPacket(8k) error: %v", err)
	}
	if pkt8k.Capabilities.FrameSize != 120 || pkt8k.Capabilities.SelectedCodec != 0x01 ||
		pkt8k.Capabilities.SampleRate != 8000 || pkt8k.Capabilities.SupportsAudio {
		t.Fatalf("unexpected 8k capabilities: %+v", pkt8k.Capabilities)
	}

	// 0x08 Remote mic open request
	pktOpen, err := ParseControlPacket([]byte{0x08})
	if err != nil || pktOpen.Kind != ControlKindRemoteMicOpen {
		t.Fatalf("ParseControlPacket(0x08) = (%+v, %v)", pktOpen, err)
	}

	// 0x04 Stream start
	pktStart, err := ParseControlPacket([]byte{0x04, 0x03, 0x02, 0x09})
	if err != nil || pktStart.Kind != ControlKindStreamStart || pktStart.StreamStart == nil {
		t.Fatalf("ParseControlPacket(0x04) = (%+v, %v)", pktStart, err)
	}
	if pktStart.StreamStart.Interaction != 0x03 || pktStart.StreamStart.Codec != 0x02 || pktStart.StreamStart.SessionID != 0x09 {
		t.Fatalf("unexpected stream start: %+v", pktStart.StreamStart)
	}

	// 0x00 Stream stop (release vs timeout)
	pktStopRel, err := ParseControlPacket([]byte{0x00, 0x00})
	if err != nil || pktStopRel.Kind != ControlKindStreamStop || pktStopRel.StreamStop.Reason != StopReasonRemoteRelease {
		t.Fatalf("ParseControlPacket(stop release) = (%+v, %v)", pktStopRel, err)
	}
	pktStopTimeout, err := ParseControlPacket([]byte{0x00, 0x08})
	if err != nil || pktStopTimeout.Kind != ControlKindStreamStop || pktStopTimeout.StreamStop.Reason != StopReasonRemoteTimeout {
		t.Fatalf("ParseControlPacket(stop timeout) = (%+v, %v)", pktStopTimeout, err)
	}

	// 0x0A Audio sync (big-endian int16 predictor at bytes[4..5], stepIndex at byte[6])
	// -1000 = 0xFC18
	pktSync, err := ParseControlPacket([]byte{0x0A, 0x00, 0x01, 0x02, 0xFC, 0x18, 0x1A})
	if err != nil || pktSync.Kind != ControlKindAudioSync || pktSync.AudioSync == nil {
		t.Fatalf("ParseControlPacket(0x0A) = (%+v, %v)", pktSync, err)
	}
	if pktSync.AudioSync.Predictor != -1000 || pktSync.AudioSync.StepIndex != 26 {
		t.Fatalf("unexpected audio sync: %+v", pktSync.AudioSync)
	}
}

func TestDecodeBatteryLevelStatus(t *testing.T) {
	// Charging: bit0=1, wired=1 (bit1), charge=1 (bit5) => 0b00100011 = 0x23
	charging := DecodeBatteryLevelStatus([]byte{0x02, 0x23, 0x00, 0x5A})
	if charging.PowerState != PowerStateCharging || !charging.HasBatteryLevel || charging.BatteryLevel != 90 {
		t.Fatalf("charging = %+v", charging)
	}

	// External power (not charging): bit0=1, wireless=1 (bit3) => 0b00001001 = 0x09
	ext := DecodeBatteryLevelStatus([]byte{0x00, 0x09, 0x00})
	if ext.PowerState != PowerStateExternalPower {
		t.Fatalf("external power = %+v", ext)
	}

	// On battery: bit0=1 => 0x01
	bat := DecodeBatteryLevelStatus([]byte{0x00, 0x01, 0x00})
	if bat.PowerState != PowerStateOnBattery {
		t.Fatalf("on battery = %+v", bat)
	}

	// Unknown / short
	unk := DecodeBatteryLevelStatus([]byte{0x00, 0x00, 0x00})
	if unk.PowerState != PowerStateUnknown {
		t.Fatalf("unknown = %+v", unk)
	}
	if short := DecodeBatteryLevelStatus([]byte{0x01}); short.PowerState != PowerStateUnknown {
		t.Fatalf("short = %+v", short)
	}
}

func TestFrameAccumulator(t *testing.T) {
	acc := NewFrameAccumulator(4)
	if frames := acc.Push([]byte{1, 2}); len(frames) != 0 || acc.PendingLen() != 2 {
		t.Fatalf("unexpected partial push: frames=%v pending=%d", frames, acc.PendingLen())
	}
	frames := acc.Push([]byte{3, 4, 5, 6, 7, 8, 9})
	if len(frames) != 2 {
		t.Fatalf("got %d frames, want 2", len(frames))
	}
	if !bytes.Equal(frames[0], []byte{1, 2, 3, 4}) || !bytes.Equal(frames[1], []byte{5, 6, 7, 8}) {
		t.Fatalf("unexpected frames: %v", frames)
	}
	if acc.PendingLen() != 1 {
		t.Fatalf("pending = %d, want 1", acc.PendingLen())
	}
	acc.Reset()
	if acc.PendingLen() != 0 {
		t.Fatalf("pending after Reset = %d, want 0", acc.PendingLen())
	}
}

func TestIMAADPCMDecoder(t *testing.T) {
	// High-nibble first (RC001 / RC003): byte 0x18 -> nibbles 0x1 (+step*1/4 + step/8 = +1) then 0x8 (-step/8)
	// Start predictor=0, stepIndex=0 (step=7):
	// Nibble 0x1: diff = 7>>3 + 7>>2 = 0 + 1 = 1 -> pred = 1, stepIndex = 0 + (-1) -> 0
	// Nibble 0x8: diff = 7>>3 = 0 -> pred = 1 - 0 = 1, stepIndex = 0
	decHi := NewIMAADPCMDecoder(false)
	samplesHi := decHi.Decode([]byte{0x18})
	wantHi := []int16{1, 1}
	if !slices.Equal(samplesHi, wantHi) {
		t.Fatalf("high-nibble-first Decode([0x18]) = %v, want %v", samplesHi, wantHi)
	}

	// Low-nibble first (ARN9): byte 0x81 -> nibbles 0x1 then 0x8 -> identical output!
	decLo := NewIMAADPCMDecoder(true)
	samplesLo := decLo.Decode([]byte{0x81})
	if !slices.Equal(samplesLo, wantHi) {
		t.Fatalf("low-nibble-first Decode([0x81]) = %v, want %v", samplesLo, wantHi)
	}

	// Sync resets state and clamps stepIndex to 0..88.
	decHi.Sync(1000, 120)
	pred, idx := decHi.State()
	if pred != 1000 || idx != 88 {
		t.Fatalf("Sync state = (%d, %d), want (1000, 88)", pred, idx)
	}
	decHi.Sync(-500, -3)
	pred, idx = decHi.State()
	if pred != -500 || idx != 0 {
		t.Fatalf("Sync negative clamp = (%d, %d), want (-500, 0)", pred, idx)
	}

	// Verify 120-byte frame produces 240 samples (15ms @ 16kHz) and clamps overflow.
	decHi.Sync(32700, 88)
	frame := bytes.Repeat([]byte{0x77}, 120)
	pcm := decHi.Decode(frame)
	if len(pcm) != 240 {
		t.Fatalf("len(pcm) = %d, want 240", len(pcm))
	}
	if pcm[0] != 32767 {
		t.Fatalf("expected positive saturation to 32767, got %d", pcm[0])
	}

	decHi.Reset()
	pred, idx = decHi.State()
	if pred != 0 || idx != 0 {
		t.Fatalf("Reset state = (%d, %d), want (0, 0)", pred, idx)
	}
}

func TestSmoothPCM(t *testing.T) {
	in := []int16{10, 20, 40, 100}
	got := SmoothPCM(in)
	// i=0: 10
	// i=1: (10 + 40 + 40) >> 2 = 90 >> 2 = 22
	// i=2: (20 + 80 + 100) >> 2 = 200 >> 2 = 50
	// i=3: 100
	want := []int16{10, 22, 50, 100}
	if !slices.Equal(got, want) {
		t.Fatalf("SmoothPCM = %v, want %v", got, want)
	}
}

func TestModelAndAdmission(t *testing.T) {
	if m, low := ModelFromDIS("RC001-V2"); m != ModelRC001 || low {
		t.Fatalf("ModelFromDIS(RC001-V2) = (%q, %v)", m, low)
	}
	if m, low := ModelFromDIS("RC003"); m != ModelRC003 || low {
		t.Fatalf("ModelFromDIS(RC003) = (%q, %v)", m, low)
	}
	if m, low := ModelFromDIS("ARN9"); m != ModelUnknown || !low {
		t.Fatalf("ModelFromDIS(ARN9) = (%q, %v)", m, low)
	}

	adopted := []string{
		"Mi RC",
		"Xiaomi Bluetooth Remote 2",
		"Xiaomi Bluetooth Remote 2 Pro",
		"小米蓝牙语音遥控器",
		"小米蓝牙遥控器2",
		"小米蓝牙遥控器2 Pro",
		"ARN9",
	}
	for _, name := range adopted {
		if !IsAdoptedAdvertisedName(name) {
			t.Errorf("IsAdoptedAdvertisedName(%q) = false, want true", name)
		}
	}

	foreign := []string{
		"Chromecast",
		"Chromecast Remote",
		"Chromecast 遥控器",
		"Remote G10",
		"RemoteG10",
		"G10",
		"Apple TV Remote",
		"",
	}
	for _, name := range foreign {
		if IsAdoptedAdvertisedName(name) {
			t.Errorf("IsAdoptedAdvertisedName(%q) = true, want false", name)
		}
	}
}

func TestDecodeAndSmoothIntoMatchesTwoPassBitForBit(t *testing.T) {
	frame := make([]byte, 120)
	for i := range frame {
		frame[i] = byte((i*73 + 19) & 0xFF)
	}
	for _, lowFirst := range []bool{true, false} {
		decTwoPass := NewIMAADPCMDecoder(lowFirst)
		decFused := NewIMAADPCMDecoder(lowFirst)
		decTwoPass.Sync(1234, 17)
		decFused.Sync(1234, 17)

		want := decTwoPass.DecodeInto(nil, frame)
		SmoothPCMInPlace(want)
		got := decFused.DecodeAndSmoothInto(nil, frame)

		if len(got) != len(want) {
			t.Fatalf("lowFirst=%v: len=%d want %d", lowFirst, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("lowFirst=%v: mismatch at sample %d: got %d want %d", lowFirst, i, got[i], want[i])
			}
		}
		p1, idx1 := decTwoPass.State()
		p2, idx2 := decFused.State()
		if p1 != p2 || idx1 != idx2 {
			t.Fatalf("lowFirst=%v: decoder state mismatch (%d,%d) vs (%d,%d)", lowFirst, p2, idx2, p1, idx1)
		}
	}
}
