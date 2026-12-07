package appicon

import (
	"bytes"
	"image/png"
	"testing"
)

func TestPNG(t *testing.T) {
	data := PNG()
	if len(data) == 0 {
		t.Fatal("expected non-empty embedded icon PNG")
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.DecodeConfig failed: %v", err)
	}
	if cfg.Width < 256 || cfg.Height < 256 || cfg.Width != cfg.Height {
		t.Fatalf("unexpected embedded icon dimensions: %dx%d", cfg.Width, cfg.Height)
	}

	// Verify returned slice is a defensive copy.
	data[0] ^= 0xff
	again := PNG()
	if again[0] == data[0] {
		t.Fatal("expected PNG() to return an independent copy")
	}
}
