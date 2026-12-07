package hid

import (
	"bytes"
	"time"

	"xiaomi-mic/internal/config"
)

const (
	// XiaomiVendorID is the Bluetooth/USB vendor ID for Xiaomi remotes.
	XiaomiVendorID uint16 = 0x2717
	// XiaomiProductID is the product ID for supported Xiaomi Bluetooth remotes.
	XiaomiProductID uint16 = 0x32B8

	// 64-bit HID usage identifiers in macOS UserKeyMapping format: (usagePage << 32) | usage.
	UsageKeyboardF5    uint64 = 0x00070000003E
	UsageAppleFn       uint64 = 0x00FF00000003
	UsageKeyboardPower uint64 = 0x000700000066
	UsageKeyboardF20   uint64 = 0x00070000006F
	UsageNull          uint64 = 0x000000000000

	reportDedupWindow = 50 * time.Millisecond
)

// CaptureMode describes how the HID monitor has opened matching devices.
type CaptureMode string

const (
	CaptureInactive  CaptureMode = "inactive"
	CaptureSeized    CaptureMode = "seized"
	CaptureMonitored CaptureMode = "monitored"
)

// Status describes the current runtime state of the HID monitor and key mapper.
type Status struct {
	Connected        bool
	Mode             CaptureMode
	VoiceRemapActive bool
	PowerSuppressed  bool
	DeviceCount      int
	LastError        string
}

// KeyMapEntry represents a single src -> dst entry in macOS IOKit UserKeyMapping.
type KeyMapEntry struct {
	Src uint64
	Dst uint64
}

// BuildVoiceKeyMappings constructs the ordered UserKeyMapping entries for the
// Xiaomi remote's hardware voice key (F5) and optional power-button suppression.
//
// The voice-key entry is always placed first so callers can write it alone
// before writing the full multi-entry table on macOS 15+.
func BuildVoiceKeyMappings(mode config.VoiceKeyMode, fnTapMode bool, suppressPower bool) []KeyMapEntry {
	var voiceDst uint64
	switch mode {
	case config.VoiceKeyLeftCommand,
		config.VoiceKeyRightCommand,
		config.VoiceKeyLeftOption,
		config.VoiceKeyRightOption:
		// Suppress hardware F5 so software injects the selected modifier via CGEvent.
		voiceDst = UsageNull
	case config.VoiceKeyFn:
		if fnTapMode {
			// Typeless tap mode suppresses hardware Fn so software emits clean Fn taps.
			voiceDst = UsageNull
		} else {
			voiceDst = UsageAppleFn
		}
	default:
		if fnTapMode {
			voiceDst = UsageNull
		} else {
			voiceDst = UsageAppleFn
		}
	}

	entries := make([]KeyMapEntry, 0, 2)
	entries = append(entries, KeyMapEntry{
		Src: UsageKeyboardF5,
		Dst: voiceDst,
	})
	if suppressPower {
		entries = append(entries, KeyMapEntry{
			Src: UsageKeyboardPower,
			Dst: UsageKeyboardF20,
		})
	}
	return entries
}

// reportDeduplicator suppresses identical HID reports arriving within a short window
// (for example, duplicate delivery across manager and device callback paths).
type reportDeduplicator struct {
	window     time.Duration
	lastReport []byte
	lastAt     time.Time
}

func newReportDeduplicator(window time.Duration) *reportDeduplicator {
	if window <= 0 {
		window = reportDedupWindow
	}
	return &reportDeduplicator{window: window}
}

func (d *reportDeduplicator) shouldProcess(report []byte, now time.Time) bool {
	if len(report) == 0 {
		return false
	}
	if !d.lastAt.IsZero() && now.Sub(d.lastAt) < d.window && bytes.Equal(d.lastReport, report) {
		return false
	}
	d.lastReport = append(d.lastReport[:0], report...)
	d.lastAt = now
	return true
}
