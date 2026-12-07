package appicon

import (
	"bytes"
	_ "embed"
)

//go:embed icon.png
var iconPNG []byte

// PNG returns a copy of the embedded XiaomiMic app icon PNG bytes.
func PNG() []byte {
	return bytes.Clone(iconPNG)
}
