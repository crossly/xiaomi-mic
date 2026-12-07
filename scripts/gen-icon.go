//go:build ignore

// gen-icon renders XiaomiMic's Apple-style squircle macOS AppIcon PNGs using
// 4x supersampled signed-distance-field (SDF) anti-aliasing.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

const refSize = 1024.0

func main() {
	outMain := flag.String("out", "assets/AppIcon.png", "output path for 1024x1024 AppIcon PNG")
	outEmbed := flag.String("embed", "internal/appicon/icon.png", "output path for embedded PNG")
	embedSize := flag.Int("embed-size", 512, "pixel size for embedded PNG")
	iconsetDir := flag.String("iconset", "", "optional .iconset directory to populate with macOS iconutil PNGs")
	flag.Parse()

	if *outMain != "" {
		if err := writeIconPNG(*outMain, 1024); err != nil {
			fatal(err)
		}
	}
	if *outEmbed != "" {
		if err := writeIconPNG(*outEmbed, *embedSize); err != nil {
			fatal(err)
		}
	}
	if *iconsetDir != "" {
		if err := os.MkdirAll(*iconsetDir, 0o755); err != nil {
			fatal(err)
		}
		entries := []struct {
			name string
			size int
		}{
			{"icon_16x16.png", 16},
			{"icon_16x16@2x.png", 32},
			{"icon_32x32.png", 32},
			{"icon_32x32@2x.png", 64},
			{"icon_128x128.png", 128},
			{"icon_128x128@2x.png", 256},
			{"icon_256x256.png", 256},
			{"icon_256x256@2x.png", 512},
			{"icon_512x512.png", 512},
			{"icon_512x512@2x.png", 1024},
		}
		for _, e := range entries {
			if err := writeIconPNG(filepath.Join(*iconsetDir, e.name), e.size); err != nil {
				fatal(err)
			}
		}
	}
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "gen-icon: %v\n", err)
	os.Exit(1)
}

func writeIconPNG(path string, size int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	img := renderIcon(size)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		return err
	}
	return f.Close()
}

func renderIcon(size int) *image.NRGBA {
	const ss = 4 // 4x4 supersampling per pixel for razor-sharp edges at every resolution
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	scale := refSize / float64(size)
	// Adaptive AA softness in 1024px reference space so 16x16 stays crisp and 1024x1024 stays silky smooth.
	aa := math.Max(1.0, scale*0.85)

	subOffsets := [ss]float64{0.125, 0.375, 0.625, 0.875}

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var accR, accG, accB, accA float64
			for sy := 0; sy < ss; sy++ {
				y := (float64(py) + subOffsets[sy]) * scale
				for sx := 0; sx < ss; sx++ {
					x := (float64(px) + subOffsets[sx]) * scale
					r, g, b, a := samplePixel(x, y, aa)
					accR += r * a
					accG += g * a
					accB += b * a
					accA += a
				}
			}
			inv := 1.0 / float64(ss*ss)
			a := accA * inv
			var r, g, b float64
			if a > 1e-6 {
				r = (accR * inv) / a
				g = (accG * inv) / a
				b = (accB * inv) / a
			}
			img.SetNRGBA(px, py, color.NRGBA{
				R: toByte(r),
				G: toByte(g),
				B: toByte(b),
				A: toByte(a),
			})
		}
	}
	return img
}

func samplePixel(x, y, aa float64) (r, g, b, a float64) {
	// Squircle geometry: [100, 924] x [100, 924], corner radius 185 (~22.5%).
	const center = 512.0
	const halfBox = 412.0
	const cornerR = 185.0

	dBox := sdRoundedBox(x-center, y-center, halfBox, halfBox, cornerR)

	// Subtle outer ambient shadow under the squircle (strictly within 10% margin).
	dShadow := sdRoundedBox(x-center, y-(center+12.0), halfBox, halfBox, cornerR)
	shadowDist := math.Max(dShadow, 0.0)
	shadowAlpha := 0.22 * math.Exp(-(shadowDist*shadowDist)/(2.0*18.0*18.0))
	if shadowAlpha > 0.001 {
		r, g, b, a = 0.22, 0.06, 0.01, shadowAlpha
	}

	covBox := smoothCoverage(dBox, aa)
	if covBox <= 0 {
		return r, g, b, a
	}

	// Base diagonal gradient (#FF7A18 top-left -> #FA621A mid -> #F24E1E bottom-right).
	// Vector from (140, 100) to (884, 924).
	t := ((x-140.0)*744.0 + (y-100.0)*824.0) / (744.0*744.0 + 824.0*824.0)
	t = clamp01(t)
	var bgR, bgG, bgB float64
	if t < 0.52 {
		u := t / 0.52
		bgR = lerp(1.0, 0.9804, u)
		bgG = lerp(0.4784, 0.3843, u)
		bgB = lerp(0.0941, 0.1020, u)
	} else {
		u := (t - 0.52) / 0.48
		bgR = lerp(0.9804, 0.9490, u)
		bgG = lerp(0.3843, 0.3059, u)
		bgB = lerp(0.1020, 0.1176, u)
	}

	// Soft top studio radial glow centered at (512, 180), radius 560.
	distGlow := math.Hypot(x-512.0, y-180.0) / 560.0
	if distGlow < 1.0 {
		glowStrength := 0.32 * math.Pow(1.0-distGlow, 1.8)
		bgR = lerp(bgR, 1.0, glowStrength)
		bgG = lerp(bgG, 0.682, glowStrength)
		bgB = lerp(bgB, 0.322, glowStrength)
	}

	// Subtle lower inner depth shading (y: 620 -> 924).
	if y > 620.0 {
		depthT := clamp01((y - 620.0) / 304.0)
		depthAlpha := 0.18 * depthT * depthT
		bgR = lerp(bgR, 0.62, depthAlpha)
		bgG = lerp(bgG, 0.13, depthAlpha)
		bgB = lerp(bgB, 0.02, depthAlpha)
	}

	// Top specular highlight rim (inner 3px edge fading down).
	if dBox > -3.5 && dBox <= 0 {
		rimDist := clamp01(1.0 - math.Abs(dBox+1.5)/2.0)
		yFade := clamp01(1.0 - (y-100.0)/520.0)
		rimAlpha := 0.38 * rimDist * yFade * yFade
		bgR = lerp(bgR, 1.0, rimAlpha)
		bgG = lerp(bgG, 1.0, rimAlpha)
		bgB = lerp(bgB, 1.0, rimAlpha)
	}

	// Foreground pure white minimalist microphone + wireless arcs.
	fgAlpha := foregroundAlpha(x, y, aa)
	if fgAlpha > 0 {
		bgR = lerp(bgR, 1.0, fgAlpha)
		bgG = lerp(bgG, 1.0, fgAlpha)
		bgB = lerp(bgB, 1.0, fgAlpha)
	}

	// Composite squircle over outer shadow.
	outA := covBox + a*(1.0-covBox)
	if outA <= 1e-6 {
		return 0, 0, 0, 0
	}
	outR := (bgR*covBox + r*a*(1.0-covBox)) / outA
	outG := (bgG*covBox + g*a*(1.0-covBox)) / outA
	outB := (bgB*covBox + b*a*(1.0-covBox)) / outA
	return outR, outG, outB, outA
}

func foregroundAlpha(x, y, aa float64) float64 {
	// 1. Microphone capsule: center (486, 413), halfW 70, halfH 127, cornerR 70 -> pill [416..556] x [286..540].
	dMic := sdRoundedBox(x-486.0, y-413.0, 70.0, 127.0, 70.0)

	// 2. Smooth U-shaped cradle: radius 118 around (486, 470), straight arms up to y=442, stroke radius 22.
	dArmLeft := sdSegment(x, y, 368.0, 442.0, 368.0, 470.0) - 22.0
	dArmRight := sdSegment(x, y, 604.0, 442.0, 604.0, 470.0) - 22.0
	dCradleArc := sdArc(x, y, 486.0, 470.0, 118.0, 0.0, math.Pi) - 22.0
	dMic = math.Min(dMic, math.Min(dArmLeft, math.Min(dArmRight, dCradleArc)))

	// 3. Stem & balanced base: stroke radius 22.
	dStem := sdSegment(x, y, 486.0, 588.0, 486.0, 704.0) - 22.0
	dBase := sdSegment(x, y, 396.0, 704.0, 576.0, 704.0) - 22.0
	dMic = math.Min(dMic, math.Min(dStem, dBase))

	alpha := smoothCoverage(dMic, aa)

	// 4. Two concentric wireless voice arcs at upper-right, centered at (564, 356).
	// Angles: -64 deg to +4 deg (in radians).
	const startRad = -64.0 * math.Pi / 180.0
	const endRad = 4.0 * math.Pi / 180.0
	dArc1 := sdArc(x, y, 564.0, 356.0, 84.0, startRad, endRad) - 19.0
	dArc2 := sdArc(x, y, 564.0, 356.0, 148.0, startRad, endRad) - 19.0

	a1 := 0.96 * smoothCoverage(dArc1, aa)
	a2 := 0.86 * smoothCoverage(dArc2, aa)
	alpha = math.Max(alpha, math.Max(a1, a2))
	return alpha
}

func sdRoundedBox(px, py, bx, by, r float64) float64 {
	qx := math.Abs(px) - (bx - r)
	qy := math.Abs(py) - (by - r)
	ox := math.Max(qx, 0)
	oy := math.Max(qy, 0)
	return math.Hypot(ox, oy) + math.Min(math.Max(qx, qy), 0) - r
}

func sdSegment(px, py, ax, ay, bx, by float64) float64 {
	pax, pay := px-ax, py-ay
	bax, bay := bx-ax, by-ay
	den := bax*bax + bay*bay
	if den <= 1e-12 {
		return math.Hypot(pax, pay)
	}
	h := clamp01((pax*bax + pay*bay) / den)
	return math.Hypot(pax-bax*h, pay-bay*h)
}

// sdArc returns distance from point (px,py) to a circular arc centered at (cx,cy)
// with radius r spanning [startAngle, endAngle] (startAngle <= endAngle, span <= 2*Pi).
func sdArc(px, py, cx, cy, r, startAngle, endAngle float64) float64 {
	dx, dy := px-cx, py-cy
	ang := math.Atan2(dy, dx)
	// Normalize ang near the midpoint of [startAngle, endAngle].
	mid := 0.5 * (startAngle + endAngle)
	for ang-mid > math.Pi {
		ang -= 2 * math.Pi
	}
	for ang-mid < -math.Pi {
		ang += 2 * math.Pi
	}
	if ang >= startAngle && ang <= endAngle {
		return math.Abs(math.Hypot(dx, dy) - r)
	}
	x1, y1 := cx+r*math.Cos(startAngle), cy+r*math.Sin(startAngle)
	x2, y2 := cx+r*math.Cos(endAngle), cy+r*math.Sin(endAngle)
	return math.Min(math.Hypot(px-x1, py-y1), math.Hypot(px-x2, py-y2))
}

func smoothCoverage(d, aa float64) float64 {
	return clamp01(0.5 - d/aa)
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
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

func toByte(v float64) uint8 {
	v = clamp01(v)
	return uint8(math.Round(v * 255.0))
}
