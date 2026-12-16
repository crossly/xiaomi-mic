package audio

import (
	"math"
	"sort"
	"strings"
	"sync"
)

const (
	// SampleRate is the fixed 16kHz PCM sample rate used by Xiaomi ATVV voice streams.
	SampleRate = 16000

	// CoreAudio AudioDeviceTransportType FourCC constants used in virtual device classification.
	TransportTypeVirtual uint32 = 0x76697274 // 'virt' (kAudioDeviceTransportTypeVirtual)
	TransportTypeUSB     uint32 = 0x75736220 // 'usb ' (kAudioDeviceTransportTypeUSB)

	minVolumeDB = -60.0
	maxVolumeDB = 20.0
	inv32768    = float32(1.0 / 32768.0)
	invRangeDB  = 1.0 / (0.0 - minVolumeDB)
)

var (
	defaultToneOnce sync.Once
	defaultToneBuf  []int16
)

// DefaultTestTone returns a cached read-only 440Hz, 1.0s, 0.15 amplitude 16kHz sine wave.
func DefaultTestTone() []int16 {
	defaultToneOnce.Do(func() {
		defaultToneBuf = GenerateTestTone(SampleRate, 440.0, 1.0, 0.15)
	})
	return defaultToneBuf
}

// VirtualChannelKind identifies the recognized virtual audio loopback driver tier.
type VirtualChannelKind string

const (
	ChannelNone         VirtualChannelKind = ""
	ChannelXiaomiMic2ch VirtualChannelKind = "xiaomimic_2ch"
	ChannelMiRemoteV2ch VirtualChannelKind = "miremote_2ch"
	ChannelBlackHole2ch VirtualChannelKind = "blackhole_2ch"
	ChannelOtherVirtual VirtualChannelKind = "other_virtual"

	XiaomiMicDriverUID        = "XiaomiMic2ch_UID"
	XiaomiMicDriverName       = "XiaomiMic 2ch"
	XiaomiMicDriverBundleName = "XiaomiMicAudio.driver"
	HALPlugInsDir             = "/Library/Audio/Plug-Ins/HAL"
)

// DeviceInfo describes a macOS CoreAudio output device.
type DeviceInfo struct {
	ID             uint32             `json:"id"`
	UID            string             `json:"uid"`
	Name           string             `json:"name"`
	OutputChannels int                `json:"outputChannels"`
	InputChannels  int                `json:"inputChannels"`
	TransportType  uint32             `json:"transportType"`
	IsVirtual      bool               `json:"isVirtual"`
	IsRecommended  bool               `json:"isRecommended"`
	ChannelKind    VirtualChannelKind `json:"channelKind"`
}

// LevelSnapshot holds instantaneous RMS/Peak audio metering statistics.
type LevelSnapshot struct {
	RMSdBFS       float64 `json:"rmsDbfs"`
	PeakdBFS      float64 `json:"peakDbfs"`
	Normalized    float64 `json:"normalized"`
	ClippingCount uint64  `json:"clippingCount"`
	Active        bool    `json:"active"`
}

// ClampVolumePercent clamps a user volume percentage to [0, 1000].
func ClampVolumePercent(percent int) int {
	if percent < 0 {
		return 0
	}
	if percent > 1000 {
		return 1000
	}
	return percent
}

// PercentToDB converts a volume percentage (0..1000) to decibels:
// 0% -> -60 dB, 100% -> 0 dB, 1000% -> +20 dB.
func PercentToDB(percent int) float64 {
	p := ClampVolumePercent(percent)
	if p <= 0 {
		return minVolumeDB
	}
	db := 20.0 * math.Log10(float64(p)/100.0)
	if db < minVolumeDB {
		return minVolumeDB
	}
	if db > maxVolumeDB {
		return maxVolumeDB
	}
	return db
}

// DBToPercent converts a decibel value [-60, +20] back to a clamped percentage [0, 1000].
func DBToPercent(db float64) int {
	if db <= minVolumeDB {
		return 0
	}
	if db >= maxVolumeDB {
		return 1000
	}
	p := int(math.Round(100.0 * math.Pow(10.0, db/20.0)))
	return ClampVolumePercent(p)
}

// PercentToLinearGain converts a volume percentage (0..1000) to a linear float32 multiplier.
// 0% returns 0.0 (silence), 100% returns 1.0, and 1000% returns 10.0 (+20 dB).
func PercentToLinearGain(percent int) float32 {
	p := ClampVolumePercent(percent)
	if p <= 0 {
		return 0
	}
	return float32(p) / 100.0
}

// GenerateTestTone synthesizes a mono 16-bit PCM sine wave.
// Zero or negative parameters fall back to 16000 Hz, 440 Hz, 1.0 s, and amplitude 0.15.
func GenerateTestTone(sampleRate int, freqHz float64, durationSec float64, amplitude float64) []int16 {
	if sampleRate <= 0 {
		sampleRate = SampleRate
	}
	if freqHz <= 0 {
		freqHz = 440.0
	}
	if durationSec <= 0 {
		durationSec = 1.0
	}
	if amplitude <= 0 {
		amplitude = 0.15
	} else if amplitude > 1.0 {
		amplitude = 1.0
	}

	totalSamples := int(math.Round(float64(sampleRate) * durationSec))
	if totalSamples <= 0 {
		return nil
	}

	out := make([]int16, totalSamples)
	scale := amplitude * 32767.0
	phaseInc := 2.0 * math.Pi * freqHz / float64(sampleRate)
	// Coupled-form recurrence oscillator: exact to <1e-11 over 16k samples without calling math.Sin per sample.
	cosW := math.Cos(phaseInc)
	sinW := math.Sin(phaseInc)
	s := 0.0
	c := 1.0
	for i := 0; i < totalSamples; i++ {
		v := math.Round(scale * s)
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		out[i] = int16(v)
		nextS := s*cosW + c*sinW
		nextC := c*cosW - s*sinW
		s, c = nextS, nextC
	}
	return out
}

// ComputeLevels calculates RMS dBFS, Peak dBFS, and a normalized [0, 1] meter value
// mapped from [-60 dBFS, 0 dBFS].
func ComputeLevels(samples []float32) (rmsDB, peakDB, norm float64) {
	if len(samples) == 0 {
		return minVolumeDB, minVolumeDB, 0
	}

	var sumSq float64
	var peak float64
	for _, s := range samples {
		f := float64(s)
		sumSq += f * f
		if f < 0 {
			f = -f
		}
		if f > peak {
			peak = f
		}
	}

	rms := math.Sqrt(sumSq / float64(len(samples)))
	rmsDB = amplitudeToDBFS(rms)
	peakDB = amplitudeToDBFS(peak)
	norm = (rmsDB - minVolumeDB) * invRangeDB
	if norm < 0 {
		norm = 0
	} else if norm > 1 {
		norm = 1
	}
	return rmsDB, peakDB, norm
}

func amplitudeToDBFS(amp float64) float64 {
	if amp <= 0 {
		return minVolumeDB
	}
	db := 20.0 * math.Log10(amp)
	if db < minVolumeDB {
		return minVolumeDB
	}
	if db > 0 {
		return 0
	}
	return db
}

// ApplyGainAndMeterInto converts int16 PCM samples into float32 in [-1, 1] inside dst,
// applying linear gain and computing clipping count + RMS/Peak dBFS in a single zero-alloc pass.
func ApplyGainAndMeterInto(dst []float32, samples []int16, gain float32) (out []float32, clips uint64, rmsDB, peakDB, norm float64) {
	n := len(samples)
	if n == 0 {
		return dst[:0], 0, minVolumeDB, minVolumeDB, 0
	}
	if cap(dst) < n {
		dst = make([]float32, n)
	} else {
		dst = dst[:n]
	}

	// Bounds check elimination hints for hot loops.
	_ = dst[n-1]
	_ = samples[n-1]

	scale := gain * inv32768
	var sumSq float32
	var peak float32

	if gain <= 1.0 && gain >= 0 {
		// Fast path (default <= 100% gain): clipping is mathematically impossible for int16 * scale.
		// 4-way unrolled float32 accumulation avoids per-sample float64 conversions and clamp branches.
		i := 0
		for ; i+3 < n; i += 4 {
			v0 := float32(samples[i]) * scale
			v1 := float32(samples[i+1]) * scale
			v2 := float32(samples[i+2]) * scale
			v3 := float32(samples[i+3]) * scale
			dst[i] = v0
			dst[i+1] = v1
			dst[i+2] = v2
			dst[i+3] = v3

			sumSq += v0*v0 + v1*v1 + v2*v2 + v3*v3

			a0 := v0
			if a0 < 0 {
				a0 = -a0
			}
			a1 := v1
			if a1 < 0 {
				a1 = -a1
			}
			a2 := v2
			if a2 < 0 {
				a2 = -a2
			}
			a3 := v3
			if a3 < 0 {
				a3 = -a3
			}
			if a0 > peak {
				peak = a0
			}
			if a1 > peak {
				peak = a1
			}
			if a2 > peak {
				peak = a2
			}
			if a3 > peak {
				peak = a3
			}
		}
		for ; i < n; i++ {
			v := float32(samples[i]) * scale
			dst[i] = v
			sumSq += v * v
			a := v
			if a < 0 {
				a = -a
			}
			if a > peak {
				peak = a
			}
		}
	} else {
		i := 0
		for ; i+3 < n; i += 4 {
			v0 := float32(samples[i]) * scale
			v1 := float32(samples[i+1]) * scale
			v2 := float32(samples[i+2]) * scale
			v3 := float32(samples[i+3]) * scale

			if v0 > 1.0 {
				v0 = 1.0
				clips++
			} else if v0 < -1.0 {
				v0 = -1.0
				clips++
			}
			if v1 > 1.0 {
				v1 = 1.0
				clips++
			} else if v1 < -1.0 {
				v1 = -1.0
				clips++
			}
			if v2 > 1.0 {
				v2 = 1.0
				clips++
			} else if v2 < -1.0 {
				v2 = -1.0
				clips++
			}
			if v3 > 1.0 {
				v3 = 1.0
				clips++
			} else if v3 < -1.0 {
				v3 = -1.0
				clips++
			}

			dst[i] = v0
			dst[i+1] = v1
			dst[i+2] = v2
			dst[i+3] = v3

			sumSq += v0*v0 + v1*v1 + v2*v2 + v3*v3
			if v0 < 0 {
				v0 = -v0
			}
			if v1 < 0 {
				v1 = -v1
			}
			if v2 < 0 {
				v2 = -v2
			}
			if v3 < 0 {
				v3 = -v3
			}
			peak = max(peak, max(max(v0, v1), max(v2, v3)))
		}
		for ; i < n; i++ {
			v := float32(samples[i]) * scale
			if v > 1.0 {
				v = 1.0
				clips++
			} else if v < -1.0 {
				v = -1.0
				clips++
			}
			dst[i] = v
			sumSq += v * v
			if v < 0 {
				v = -v
			}
			if v > peak {
				peak = v
			}
		}
	}

	rms := math.Sqrt(float64(sumSq) / float64(n))
	rmsDB = amplitudeToDBFS(rms)
	peakDB = amplitudeToDBFS(float64(peak))
	norm = (rmsDB - minVolumeDB) * invRangeDB
	if norm < 0 {
		norm = 0
	} else if norm > 1 {
		norm = 1
	}
	return dst, clips, rmsDB, peakDB, norm
}

// ApplyGainAndClamp converts int16 PCM samples to float32 in [-1, 1], applying linear gain
// and counting any clipped samples.
func ApplyGainAndClamp(samples []int16, gain float32) (out []float32, clips uint64) {
	n := len(samples)
	if n == 0 {
		return nil, 0
	}
	out = make([]float32, n)
	scale := gain * inv32768
	for i, s := range samples {
		v := float32(s) * scale
		if v > 1.0 {
			v = 1.0
			clips++
		} else if v < -1.0 {
			v = -1.0
			clips++
		}
		out[i] = v
	}
	return out, clips
}

var knownVirtualDevicePatterns = []string{
	"xiaomimic",
	"miremotev",
	"miremotebridge",
	"blackhole",
	"sayall",
	"vb-cable",
	"loopback",
	"soundflower",
	"virtual",
}

// IsVirtualDeviceName returns true when a CoreAudio device name matches known virtual audio drivers.
func IsVirtualDeviceName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, pat := range knownVirtualDevicePatterns {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

// ClassifyVirtualChannel classifies a CoreAudio device using UID-first matching, then
// name and transport type fallbacks, returning (kind, isVirtual, isRecommended).
func ClassifyVirtualChannel(uid, name string, transportType uint32, inCh, outCh int) (VirtualChannelKind, bool, bool) {
	trimmedUID := strings.TrimSpace(uid)
	lowerName := strings.ToLower(strings.TrimSpace(name))
	isDuplex := inCh > 0 && outCh > 0

	switch {
	case strings.EqualFold(trimmedUID, XiaomiMicDriverUID):
		return ChannelXiaomiMic2ch, true, true
	case strings.EqualFold(trimmedUID, "MiRemoteV2ch_UID"):
		return ChannelMiRemoteV2ch, true, true
	case strings.EqualFold(trimmedUID, "BlackHole2ch_UID"):
		return ChannelBlackHole2ch, true, true
	}

	if isDuplex {
		if strings.Contains(lowerName, "xiaomimic 2ch") ||
			strings.Contains(lowerName, "xiaomimic2ch") ||
			strings.Contains(lowerName, "xiaomimic audio") {
			return ChannelXiaomiMic2ch, true, true
		}
		if strings.Contains(lowerName, "miremotev 2ch") ||
			strings.Contains(lowerName, "miremotev2ch") ||
			strings.Contains(lowerName, "sayall") {
			return ChannelMiRemoteV2ch, true, true
		}
		if strings.Contains(lowerName, "blackhole 2ch") ||
			strings.Contains(lowerName, "blackhole") {
			return ChannelBlackHole2ch, true, true
		}
	}

	if IsVirtualDeviceName(lowerName) || transportType == TransportTypeVirtual {
		return ChannelOtherVirtual, true, isDuplex
	}
	return ChannelNone, false, false
}

func deviceSortRank(d DeviceInfo) int {
	switch d.ChannelKind {
	case ChannelXiaomiMic2ch:
		if d.IsRecommended {
			return 0
		}
		return 5
	case ChannelMiRemoteV2ch:
		if d.IsRecommended {
			return 1
		}
		return 6
	case ChannelBlackHole2ch:
		if d.IsRecommended {
			return 2
		}
		return 7
	case ChannelOtherVirtual:
		if d.IsRecommended {
			return 3
		}
		return 8
	default:
		if d.IsVirtual {
			if d.IsRecommended {
				return 4
			}
			return 9
		}
		return 10
	}
}

// SortOutputDevices orders ChannelMiRemoteV2ch first, ChannelBlackHole2ch second,
// ChannelOtherVirtual (recommended duplex first) next, and standard devices alphabetically.
func SortOutputDevices(devices []DeviceInfo) {
	sort.SliceStable(devices, func(i, j int) bool {
		a, b := devices[i], devices[j]
		ra, rb := deviceSortRank(a), deviceSortRank(b)
		if ra != rb {
			return ra < rb
		}
		na, nb := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if na != nb {
			return na < nb
		}
		return a.UID < b.UID
	})
}

// FindPreferredVirtualDevice returns a copy of the highest-priority virtual audio device,
// or nil if no virtual device is present.
func FindPreferredVirtualDevice(devices []DeviceInfo) *DeviceInfo {
	var (
		best     DeviceInfo
		bestRank = 10
		found    bool
	)
	for _, d := range devices {
		if !d.IsVirtual && d.ChannelKind == ChannelNone {
			continue
		}
		rank := deviceSortRank(d)
		if !found || rank < bestRank {
			best = d
			bestRank = rank
			found = true
		}
	}
	if !found {
		return nil
	}
	cp := best
	return &cp
}
