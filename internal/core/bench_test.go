package core

import (
	"io"
	"log"
	"testing"

	"xiaomi-mic/internal/audio"
	"xiaomi-mic/internal/permissions"
)

func newBenchController(b *testing.B) *Controller {
	b.Helper()
	fakePerms := &mockPerms{
		snap: permissions.Snapshot{
			Bluetooth:       permissions.StatusGranted,
			InputMonitoring: permissions.StatusGranted,
			Accessibility:   permissions.StatusGranted,
			Microphone:      permissions.StatusGranted,
		},
	}
	ctrl := NewControllerWithDeps("", Deps{
		BLE:         &mockBLE{},
		Audio:       &mockAudio{},
		HID:         &mockHID{},
		Input:       &mockInjector{},
		Permissions: fakePerms,
		Startup:     &mockStartup{},
		Logger:      log.New(io.Discard, "", 0),
	})
	if err := ctrl.Start(); err != nil {
		b.Fatalf("Start: %v", err)
	}
	b.Cleanup(func() { _ = ctrl.Close() })
	return ctrl
}

func BenchmarkControllerSnapshot(b *testing.B) {
	ctrl := newBenchController(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ctrl.Snapshot()
	}
}

func BenchmarkControllerEmitSnapshot(b *testing.B) {
	ctrl := newBenchController(b)
	u1 := ctrl.Subscribe(func(Snapshot) {})
	u2 := ctrl.Subscribe(func(Snapshot) {})
	defer u1()
	defer u2()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctrl.emitSnapshot()
	}
}

func BenchmarkControllerHandleAudioLevel(b *testing.B) {
	ctrl := newBenchController(b)
	u := ctrl.SubscribeLevel(func(audio.LevelSnapshot) {})
	defer u()

	lvl := audio.LevelSnapshot{RMSdBFS: -18.5, PeakdBFS: -12.0, Normalized: 0.69, Active: true}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctrl.handleAudioLevel(lvl)
	}
}

func BenchmarkControllerHandleHIDReport(b *testing.B) {
	ctrl := newBenchController(b)
	ctrl.SetCustomMappingEnabled(true)

	press := []uint16{0x28}
	release := []uint16{}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ctrl.handleHIDReport(press)
		ctrl.handleHIDReport(release)
	}
}
