package ui

import (
	"testing"

	"xiaomi-mic/internal/i18n"
)

func BenchmarkBuildActionOptions(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = buildActionOptions(i18n.LangZhHans)
	}
}

func BenchmarkShortcutKeyName(b *testing.B) {
	codes := []uint16{0, 13, 49, 103, 111}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range codes {
			_ = shortcutKeyName(c)
		}
	}
}

func BenchmarkTrayIconRenderFresh(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		img := newTemplateCanvas()
		drawMicBase(img, 14.0, true)
		strokeArcAA(img, 20.5, 14.0, 5.2, -0.68, 0.68, 2.1)
		strokeArcAA(img, 20.5, 14.0, 9.4, -0.76, 0.76, 2.1)
		_ = encodePNG(img)
	}
}
