package hid

import (
	"slices"
	"testing"
	"time"

	"xiaomi-mic/internal/config"
)

func TestBuildVoiceKeyMappings(t *testing.T) {
	tests := []struct {
		name          string
		mode          config.VoiceKeyMode
		fnTapMode     bool
		suppressPower bool
		want          []KeyMapEntry
	}{
		{
			name:          "fn hold mode without power suppression",
			mode:          config.VoiceKeyFn,
			fnTapMode:     false,
			suppressPower: false,
			want: []KeyMapEntry{
				{Src: UsageKeyboardF5, Dst: UsageAppleFn},
			},
		},
		{
			name:          "fn hold mode with power suppression",
			mode:          config.VoiceKeyFn,
			fnTapMode:     false,
			suppressPower: true,
			want: []KeyMapEntry{
				{Src: UsageKeyboardF5, Dst: UsageAppleFn},
				{Src: UsageKeyboardPower, Dst: UsageKeyboardF20},
			},
		},
		{
			name:          "fn tap mode (typeless) suppresses hardware F5",
			mode:          config.VoiceKeyFn,
			fnTapMode:     true,
			suppressPower: false,
			want: []KeyMapEntry{
				{Src: UsageKeyboardF5, Dst: UsageNull},
			},
		},
		{
			name:          "fn tap mode with power suppression",
			mode:          config.VoiceKeyFn,
			fnTapMode:     true,
			suppressPower: true,
			want: []KeyMapEntry{
				{Src: UsageKeyboardF5, Dst: UsageNull},
				{Src: UsageKeyboardPower, Dst: UsageKeyboardF20},
			},
		},
		{
			name:          "left command mode suppresses F5",
			mode:          config.VoiceKeyLeftCommand,
			fnTapMode:     false,
			suppressPower: false,
			want: []KeyMapEntry{
				{Src: UsageKeyboardF5, Dst: UsageNull},
			},
		},
		{
			name:          "right command mode with power suppression",
			mode:          config.VoiceKeyRightCommand,
			fnTapMode:     false,
			suppressPower: true,
			want: []KeyMapEntry{
				{Src: UsageKeyboardF5, Dst: UsageNull},
				{Src: UsageKeyboardPower, Dst: UsageKeyboardF20},
			},
		},
		{
			name:          "left option mode suppresses F5",
			mode:          config.VoiceKeyLeftOption,
			fnTapMode:     true,
			suppressPower: false,
			want: []KeyMapEntry{
				{Src: UsageKeyboardF5, Dst: UsageNull},
			},
		},
		{
			name:          "right option mode with power suppression",
			mode:          config.VoiceKeyRightOption,
			fnTapMode:     false,
			suppressPower: true,
			want: []KeyMapEntry{
				{Src: UsageKeyboardF5, Dst: UsageNull},
				{Src: UsageKeyboardPower, Dst: UsageKeyboardF20},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildVoiceKeyMappings(tc.mode, tc.fnTapMode, tc.suppressPower)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("BuildVoiceKeyMappings(%q, %v, %v) = %+v, want %+v",
					tc.mode, tc.fnTapMode, tc.suppressPower, got, tc.want)
			}
		})
	}
}

func TestReportDeduplicator(t *testing.T) {
	dedup := newReportDeduplicator(50 * time.Millisecond)
	t0 := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)

	pressReport := []byte{0x01, 0x28, 0x00, 0x00, 0x00, 0x00, 0x00}
	releaseReport := []byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}

	if dedup.shouldProcess(nil, t0) {
		t.Fatal("empty report should not be processed")
	}

	if !dedup.shouldProcess(pressReport, t0) {
		t.Fatal("first report should be processed")
	}
	if dedup.shouldProcess(pressReport, t0.Add(10*time.Millisecond)) {
		t.Fatal("duplicate report within 50ms should be suppressed")
	}
	if dedup.shouldProcess(pressReport, t0.Add(49*time.Millisecond)) {
		t.Fatal("duplicate report at 49ms should be suppressed")
	}
	if !dedup.shouldProcess(pressReport, t0.Add(50*time.Millisecond)) {
		t.Fatal("identical report at 50ms boundary should be processed")
	}
	if !dedup.shouldProcess(releaseReport, t0.Add(55*time.Millisecond)) {
		t.Fatal("different report within 50ms should be processed")
	}
	if dedup.shouldProcess(releaseReport, t0.Add(75*time.Millisecond)) {
		t.Fatal("duplicate release report within 50ms should be suppressed")
	}
}

func TestMonitorLifecycle(t *testing.T) {
	m := NewMonitor()
	defer func() {
		if err := m.Close(); err != nil {
			t.Fatalf("Close() failed: %v", err)
		}
	}()

	if st := m.Status(); st.Mode != CaptureInactive || st.Connected {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// Start may succeed or return a permission error depending on host TCC state;
	// either way, Stop/Close must be safe and leave status inactive.
	_ = m.Start()
	m.Stop()

	if st := m.Status(); st.Mode != CaptureInactive || st.Connected {
		t.Fatalf("expected inactive status after Stop, got %+v", st)
	}
}
