package keymap

import (
	"testing"

	"xiaomi-mic/internal/config"
)

func BenchmarkParseHIDAndGesture(b *testing.B) {
	eng := NewGestureEngine(GestureConfig{}, config.DefaultButtonBindings(), func(GestureEvent) {})
	defer eng.Close()

	press := []byte{0x01, 0x28, 0x00, 0x00, 0x00, 0x00, 0x00}
	release := []byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		eng.HandleHIDReport(press)
		eng.HandleHIDReport(release)
	}
}

func BenchmarkFindAction(b *testing.B) {
	ids := []config.ActionID{
		config.ActionEscape,
		config.ActionShowDesktop,
		config.ActionPlayPause,
		config.ActionOpenApp,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, id := range ids {
			_, _ = FindAction(id)
		}
	}
}
