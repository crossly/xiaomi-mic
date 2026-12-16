package ui

import (
	"encoding/binary"
	"hash/adler32"
	"hash/crc32"
	"image"
	"math"
	"sync"
)

const trayIconSize = 36 // 18pt @2x Retina

var (
	iconIdleOnce      sync.Once
	iconConnectedOnce sync.Once
	iconStreamingOnce sync.Once

	iconIdleBytes      []byte
	iconConnectedBytes []byte
	iconStreamingBytes []byte
)

// TrayIconIdle returns a 36x36 monochrome template PNG representing an idle/disconnected microphone.
func TrayIconIdle() []byte {
	iconIdleOnce.Do(func() {
		img := newTemplateCanvas()
		drawMicBase(img, 18.0, false)
		iconIdleBytes = encodePNG(img)
	})
	return iconIdleBytes
}

// TrayIconConnected returns a 36x36 monochrome template PNG representing a connected remote microphone.
func TrayIconConnected() []byte {
	iconConnectedOnce.Do(func() {
		img := newTemplateCanvas()
		drawMicBase(img, 17.0, true)
		// Crisp status badge dot at top-right.
		fillCircleAA(img, 28.5, 9.0, 3.2)
		iconConnectedBytes = encodePNG(img)
	})
	return iconConnectedBytes
}

// TrayIconStreaming returns a 36x36 monochrome template PNG representing an active voice audio stream.
func TrayIconStreaming() []byte {
	iconStreamingOnce.Do(func() {
		img := newTemplateCanvas()
		drawMicBase(img, 14.0, true)
		// Two curved sound wave arcs radiating to the right.
		strokeArcAA(img, 20.5, 14.0, 5.2, -0.68, 0.68, 2.1)
		strokeArcAA(img, 20.5, 14.0, 9.4, -0.76, 0.76, 2.1)
		iconStreamingBytes = encodePNG(img)
	})
	return iconStreamingBytes
}

func newTemplateCanvas() *image.NRGBA {
	return image.NewNRGBA(image.Rect(0, 0, trayIconSize, trayIconSize))
}

// encodePNG writes a compact RFC-2083 stored-block RGBA PNG directly into a single pre-sized buffer,
// avoiding compress/flate's ~800 KB writer allocation for tiny 36x36 template tray icons.
func encodePNG(img *image.NRGBA) []byte {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	rowBytes := w * 4
	rawLen := h * (1 + rowBytes) // 1 filter byte (0) + RGBA row per scanline
	// zlib stream: 2-byte header + 5-byte stored-block header + rawLen + 4-byte Adler-32
	idatPayloadLen := 2 + 5 + rawLen + 4
	// PNG total: 8 sig + (12+13 IHDR) + (12+idatPayloadLen IDAT) + (12 IEND)
	totalLen := 8 + 25 + 12 + idatPayloadLen + 12

	out := make([]byte, totalLen)
	pos := 0

	// PNG signature
	copy(out[pos:], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	pos += 8

	// IHDR chunk (13 bytes payload)
	binary.BigEndian.PutUint32(out[pos:], 13)
	pos += 4
	ihdrStart := pos
	copy(out[pos:], "IHDR")
	pos += 4
	binary.BigEndian.PutUint32(out[pos:], uint32(w))
	binary.BigEndian.PutUint32(out[pos+4:], uint32(h))
	out[pos+8] = 8  // bit depth
	out[pos+9] = 6  // color type: Truecolor + Alpha (RGBA)
	out[pos+10] = 0 // compression method: deflate
	out[pos+11] = 0 // filter method: adaptive
	out[pos+12] = 0 // interlace: none
	pos += 13
	binary.BigEndian.PutUint32(out[pos:], crc32.ChecksumIEEE(out[ihdrStart:pos]))
	pos += 4

	// IDAT chunk (uncompressed stored deflate block; rawLen <= 65535 for 36x36)
	binary.BigEndian.PutUint32(out[pos:], uint32(idatPayloadLen))
	pos += 4
	idatStart := pos
	copy(out[pos:], "IDAT")
	pos += 4
	// zlib header: CMF=0x78 (deflate 32K), FLG=0x01 (check bits, no dict)
	out[pos] = 0x78
	out[pos+1] = 0x01
	pos += 2
	// Deflate final stored block header: BFINAL=1, BTYPE=00 -> 0x01, LEN, NLEN
	out[pos] = 0x01
	binary.LittleEndian.PutUint16(out[pos+1:], uint16(rawLen))
	binary.LittleEndian.PutUint16(out[pos+3:], ^uint16(rawLen))
	pos += 5

	rawStart := pos
	for y := 0; y < h; y++ {
		out[pos] = 0 // Filter type 0 (None)
		pos++
		srcOff := y * img.Stride
		copy(out[pos:pos+rowBytes], img.Pix[srcOff:srcOff+rowBytes])
		pos += rowBytes
	}
	binary.BigEndian.PutUint32(out[pos:], adler32.Checksum(out[rawStart:pos]))
	pos += 4
	binary.BigEndian.PutUint32(out[pos:], crc32.ChecksumIEEE(out[idatStart:pos]))
	pos += 4

	// IEND chunk
	binary.BigEndian.PutUint32(out[pos:], 0)
	pos += 4
	iendStart := pos
	copy(out[pos:], "IEND")
	pos += 4
	binary.BigEndian.PutUint32(out[pos:], crc32.ChecksumIEEE(out[iendStart:pos]))
	return out
}

func drawMicBase(img *image.NRGBA, cx float64, filled bool) {
	// Capsule head: centered at (cx, 12.5), half-width 4.0, straight body half-height 3.5 -> total height ~15px.
	if filled {
		fillCapsuleAA(img, cx, 9.5, cx, 16.0, 3.9)
	} else {
		strokeCapsuleAA(img, cx, 9.5, cx, 16.0, 4.0, 2.0)
	}
	// Cradle U-arc below capsule: centered at (cx, 16.0), radius 7.2, bottom half [0..pi].
	strokeArcAA(img, cx, 16.0, 7.2, 0.0, math.Pi, 2.1)
	// Vertical stand stem.
	strokeSegmentAA(img, cx, 23.2, cx, 28.5, 2.1)
	// Horizontal base.
	strokeSegmentAA(img, cx-4.8, 28.5, cx+4.8, 28.5, 2.1)
}

func blendPixel(img *image.NRGBA, x, y int, alpha float64) {
	if alpha <= 0 || x < 0 || y < 0 || x >= trayIconSize || y >= trayIconSize {
		return
	}
	if alpha > 1 {
		alpha = 1
	}
	a := uint8(alpha*255.0 + 0.5)
	off := y*img.Stride + x*4 + 3
	if a > img.Pix[off] {
		img.Pix[off] = a
	}
}

func clampBounds(minV, maxV float64) (int, int) {
	lo := int(math.Floor(minV))
	if lo < 0 {
		lo = 0
	}
	hi := int(math.Ceil(maxV))
	if hi > trayIconSize {
		hi = trayIconSize
	}
	return lo, hi
}

func aaCoverage(dist float64) float64 {
	// 1px anti-aliased edge transition around 0.
	return clamp01(0.5 - dist)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func distToSegment(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	lenSq := dx*dx + dy*dy
	if lenSq == 0 {
		rx, ry := px-ax, py-ay
		return math.Sqrt(rx*rx + ry*ry)
	}
	t := clamp01(((px-ax)*dx + (py-ay)*dy) / lenSq)
	rx := px - (ax + t*dx)
	ry := py - (ay + t*dy)
	return math.Sqrt(rx*rx + ry*ry)
}

func fillCircleAA(img *image.NRGBA, cx, cy, r float64) {
	pad := r + 1.5
	x0, x1 := clampBounds(cx-pad, cx+pad)
	y0, y1 := clampBounds(cy-pad, cy+pad)
	for y := y0; y < y1; y++ {
		dy := float64(y) + 0.5 - cy
		dy2 := dy * dy
		for x := x0; x < x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Sqrt(dx*dx+dy2) - r
			if d < 0.5 {
				blendPixel(img, x, y, aaCoverage(d))
			}
		}
	}
}

func fillCapsuleAA(img *image.NRGBA, ax, ay, bx, by, r float64) {
	pad := r + 1.5
	x0, x1 := clampBounds(math.Min(ax, bx)-pad, math.Max(ax, bx)+pad)
	y0, y1 := clampBounds(math.Min(ay, by)-pad, math.Max(ay, by)+pad)
	for y := y0; y < y1; y++ {
		py := float64(y) + 0.5
		for x := x0; x < x1; x++ {
			d := distToSegment(float64(x)+0.5, py, ax, ay, bx, by) - r
			if d < 0.5 {
				blendPixel(img, x, y, aaCoverage(d))
			}
		}
	}
}

func strokeCapsuleAA(img *image.NRGBA, ax, ay, bx, by, r, strokeW float64) {
	half := strokeW / 2.0
	pad := r + half + 1.5
	x0, x1 := clampBounds(math.Min(ax, bx)-pad, math.Max(ax, bx)+pad)
	y0, y1 := clampBounds(math.Min(ay, by)-pad, math.Max(ay, by)+pad)
	for y := y0; y < y1; y++ {
		py := float64(y) + 0.5
		for x := x0; x < x1; x++ {
			d := math.Abs(distToSegment(float64(x)+0.5, py, ax, ay, bx, by)-r) - half
			if d < 0.5 {
				blendPixel(img, x, y, aaCoverage(d))
			}
		}
	}
}

func strokeSegmentAA(img *image.NRGBA, ax, ay, bx, by, strokeW float64) {
	half := strokeW / 2.0
	pad := half + 1.5
	x0, x1 := clampBounds(math.Min(ax, bx)-pad, math.Max(ax, bx)+pad)
	y0, y1 := clampBounds(math.Min(ay, by)-pad, math.Max(ay, by)+pad)
	for y := y0; y < y1; y++ {
		py := float64(y) + 0.5
		for x := x0; x < x1; x++ {
			d := distToSegment(float64(x)+0.5, py, ax, ay, bx, by) - half
			if d < 0.5 {
				blendPixel(img, x, y, aaCoverage(d))
			}
		}
	}
}

func strokeArcAA(img *image.NRGBA, cx, cy, r, startAngle, endAngle, strokeW float64) {
	half := strokeW / 2.0
	pad := r + half + 1.5
	x0, x1 := clampBounds(cx-pad, cx+pad)
	y0, y1 := clampBounds(cy-pad, cy+pad)
	sx, sy := cx+r*math.Cos(startAngle), cy+r*math.Sin(startAngle)
	ex, ey := cx+r*math.Cos(endAngle), cy+r*math.Sin(endAngle)
	for y := y0; y < y1; y++ {
		py := float64(y) + 0.5
		dy := py - cy
		dy2 := dy * dy
		for x := x0; x < x1; x++ {
			px := float64(x) + 0.5
			dx := px - cx
			rad := math.Sqrt(dx*dx + dy2)
			// Fast radial reject before expensive Atan2.
			if math.Abs(rad-r) > half+1.5 {
				continue
			}
			ang := math.Atan2(dy, dx)
			var d float64
			if angleInRange(ang, startAngle, endAngle) {
				d = math.Abs(rad-r) - half
			} else {
				d1x, d1y := px-sx, py-sy
				d2x, d2y := px-ex, py-ey
				d1 := math.Sqrt(d1x*d1x + d1y*d1y)
				d2 := math.Sqrt(d2x*d2x + d2y*d2y)
				d = math.Min(d1, d2) - half
			}
			if d < 0.5 {
				blendPixel(img, x, y, aaCoverage(d))
			}
		}
	}
}

func angleInRange(ang, start, end float64) bool {
	// Normalize into [-pi, pi] range checks assuming start <= end and span <= 2*pi.
	for ang < start {
		ang += 2 * math.Pi
	}
	for ang > start+2*math.Pi {
		ang -= 2 * math.Pi
	}
	return ang >= start && ang <= end
}
