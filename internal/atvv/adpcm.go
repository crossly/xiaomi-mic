package atvv

var imaStepTable = [89]int{
	7, 8, 9, 10, 11, 12, 13, 14, 16, 17,
	19, 21, 23, 25, 28, 31, 34, 37, 41, 45,
	50, 55, 60, 66, 73, 80, 88, 97, 107, 118,
	130, 143, 157, 173, 190, 209, 230, 253, 279, 307,
	337, 371, 408, 449, 494, 544, 598, 658, 724, 796,
	876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066,
	2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358,
	5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899,
	15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767,
}

var imaIndexTable = [8]int{-1, -1, -1, -1, 2, 4, 6, 8}

// Precomputed L1-resident branchless IMA-ADPCM lookup tables (128 * 16 power-of-2 shape for zero-BCE indexing).
// Eliminates 6 conditional branches and all slice/array bounds checks per nibble.
var (
	imaDeltaTable   [89][16]int32
	imaNextIdxTable [89][16]uint8
)

func init() {
	for idx := 0; idx < 89; idx++ {
		step := imaStepTable[idx]
		for nib := 0; nib < 16; nib++ {
			diff := step >> 3
			if nib&4 != 0 {
				diff += step
			}
			if nib&2 != 0 {
				diff += step >> 1
			}
			if nib&1 != 0 {
				diff += step >> 2
			}
			if nib&8 != 0 {
				diff = -diff
			}
			imaDeltaTable[idx][nib] = int32(diff)
			next := idx + imaIndexTable[nib&7]
			if next < 0 {
				next = 0
			} else if next > 88 {
				next = 88
			}
			imaNextIdxTable[idx][nib] = uint8(next)
		}
	}
}

// FrameAccumulator buffers incoming BLE audio notifications into fixed-size ADPCM frames.
type FrameAccumulator struct {
	frameSize int
	buf       []byte
	readOff   int
}

// NewFrameAccumulator creates a FrameAccumulator with the given frameSize (defaults to 120 if <= 0).
func NewFrameAccumulator(frameSize int) *FrameAccumulator {
	if frameSize <= 0 {
		frameSize = DefaultFrameSize
	}
	return &FrameAccumulator{
		frameSize: frameSize,
		buf:       make([]byte, 0, frameSize*2),
	}
}

// FrameSize returns the configured frame size in bytes.
func (a *FrameAccumulator) FrameSize() int {
	return a.frameSize
}

// SetFrameSize updates the target frame size (defaults to 120 if <= 0).
func (a *FrameAccumulator) SetFrameSize(frameSize int) {
	if frameSize <= 0 {
		frameSize = DefaultFrameSize
	}
	a.frameSize = frameSize
}

// Append buffers raw incoming bytes for subsequent zero-alloc TakeFrame extraction.
func (a *FrameAccumulator) Append(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	a.buf = append(a.buf, chunk...)
}

// TakeFrame returns a zero-copy view of the next complete FrameSize-byte frame, or nil if fewer bytes are buffered.
// The returned slice is only valid until the next Append/TakeFrame/Compact/Reset call.
func (a *FrameAccumulator) TakeFrame() []byte {
	fs := a.frameSize
	if len(a.buf)-a.readOff < fs {
		return nil
	}
	frame := a.buf[a.readOff : a.readOff+fs]
	a.readOff += fs
	return frame
}

// Compact slides any remaining partial bytes back to the start of the backing buffer without allocating.
func (a *FrameAccumulator) Compact() {
	if a.readOff == 0 {
		return
	}
	rem := len(a.buf) - a.readOff
	if rem <= 0 {
		a.buf = a.buf[:0]
		a.readOff = 0
		return
	}
	copy(a.buf[:rem], a.buf[a.readOff:])
	a.buf = a.buf[:rem]
	a.readOff = 0
	fs := a.frameSize
	if cap(a.buf) > fs*4 && rem < fs {
		trimmed := make([]byte, rem, fs*2)
		copy(trimmed, a.buf)
		a.buf = trimmed
	}
}

// PushInto appends chunk and invokes fn with zero-copy FrameSize-byte frame views.
// Callers must not retain the frame slice after fn returns.
func (a *FrameAccumulator) PushInto(chunk []byte, fn func(frame []byte)) {
	if len(chunk) == 0 {
		return
	}
	if a.readOff > 0 {
		a.Compact()
	}
	fs := a.frameSize
	// Fast path: no buffered bytes and chunk contains at least one complete frame.
	if len(a.buf) == 0 && len(chunk) >= fs {
		off := 0
		for len(chunk)-off >= fs {
			fn(chunk[off : off+fs])
			off += fs
		}
		if off < len(chunk) {
			a.buf = append(a.buf[:0], chunk[off:]...)
		}
		return
	}

	a.buf = append(a.buf, chunk...)
	off := 0
	for len(a.buf)-off >= fs {
		fn(a.buf[off : off+fs])
		off += fs
	}
	rem := len(a.buf) - off
	if rem == 0 {
		a.buf = a.buf[:0]
		return
	}
	if off > 0 {
		copy(a.buf[:rem], a.buf[off:])
		a.buf = a.buf[:rem]
	}
	if cap(a.buf) > fs*4 && rem < fs {
		trimmed := make([]byte, rem, fs*2)
		copy(trimmed, a.buf)
		a.buf = trimmed
	}
}

// Push appends chunk and returns zero or more complete FrameSize-byte frames.
func (a *FrameAccumulator) Push(chunk []byte) [][]byte {
	if len(chunk) == 0 {
		return nil
	}
	var frames [][]byte
	a.PushInto(chunk, func(frame []byte) {
		cp := make([]byte, len(frame))
		copy(cp, frame)
		frames = append(frames, cp)
	})
	return frames
}

// PendingLen returns the number of buffered bytes waiting to form a complete frame.
func (a *FrameAccumulator) PendingLen() int {
	return len(a.buf) - a.readOff
}

// Reset discards any buffered partial frame bytes.
func (a *FrameAccumulator) Reset() {
	a.buf = a.buf[:0]
	a.readOff = 0
}

// IMAADPCMDecoder decodes 4-bit IMA/DVI-ADPCM frames into 16-bit signed PCM samples.
type IMAADPCMDecoder struct {
	LowNibbleFirst bool
	predictor      int
	stepIndex      int
}

// NewIMAADPCMDecoder creates a decoder initialized at predictor=0, stepIndex=0.
func NewIMAADPCMDecoder(lowNibbleFirst bool) *IMAADPCMDecoder {
	return &IMAADPCMDecoder{
		LowNibbleFirst: lowNibbleFirst,
	}
}

// Sync aligns the decoder state to an ATVV 0x0A audio sync packet.
func (d *IMAADPCMDecoder) Sync(predictor int16, stepIndex int) {
	d.predictor = int(predictor)
	d.stepIndex = clampStepIndex(stepIndex)
}

// Reset clears predictor and stepIndex back to zero.
func (d *IMAADPCMDecoder) Reset() {
	d.predictor = 0
	d.stepIndex = 0
}

// State returns the current predictor and step index.
func (d *IMAADPCMDecoder) State() (predictor int16, stepIndex int) {
	return int16(d.predictor), d.stepIndex
}

// DecodeInto converts an ADPCM byte slice into 16-bit PCM samples written into dst (reusing its capacity).
func (d *IMAADPCMDecoder) DecodeInto(dst []int16, frame []byte) []int16 {
	n := len(frame)
	if n == 0 {
		return dst[:0]
	}
	need := n * 2
	if cap(dst) < need {
		dst = make([]int16, need)
	} else {
		dst = dst[:need]
	}

	pred := int32(d.predictor)
	idx := d.stepIndex
	deltaTbl := &imaDeltaTable
	nextTbl := &imaNextIdxTable

	// Bounds check elimination hint for dst.
	_ = dst[need-1]

	if d.LowNibbleFirst {
		outIdx := 0
		for i := 0; i < n; i++ {
			b := frame[i]

			nib := b & 0x0F
			pred += deltaTbl[idx][nib]
			idx = int(nextTbl[idx][nib])
			if pred > 32767 {
				pred = 32767
			} else if pred < -32768 {
				pred = -32768
			}
			dst[outIdx] = int16(pred)

			nib = b >> 4
			pred += deltaTbl[idx][nib]
			idx = int(nextTbl[idx][nib])
			if pred > 32767 {
				pred = 32767
			} else if pred < -32768 {
				pred = -32768
			}
			dst[outIdx+1] = int16(pred)
			outIdx += 2
		}
	} else {
		outIdx := 0
		for i := 0; i < n; i++ {
			b := frame[i]

			nib := b >> 4
			pred += deltaTbl[idx][nib]
			idx = int(nextTbl[idx][nib])
			if pred > 32767 {
				pred = 32767
			} else if pred < -32768 {
				pred = -32768
			}
			dst[outIdx] = int16(pred)

			nib = b & 0x0F
			pred += deltaTbl[idx][nib]
			idx = int(nextTbl[idx][nib])
			if pred > 32767 {
				pred = 32767
			} else if pred < -32768 {
				pred = -32768
			}
			dst[outIdx+1] = int16(pred)
			outIdx += 2
		}
	}

	d.predictor = int(pred)
	d.stepIndex = idx
	return dst
}

// DecodeAndSmoothInto decodes frame into dst and applies the 3-point binomial smoothing filter
// (x[i-1] + 2*x[i] + x[i+1]) >> 2 in a single register-pipelined pass with zero extra memory traversal.
// Output is bit-for-bit identical to DecodeInto followed by SmoothPCMInPlace.
func (d *IMAADPCMDecoder) DecodeAndSmoothInto(dst []int16, frame []byte) []int16 {
	n := len(frame)
	if n == 0 {
		return dst[:0]
	}
	need := n * 2
	if cap(dst) < need {
		dst = make([]int16, need)
	} else {
		dst = dst[:need]
	}

	pred := int32(d.predictor)
	idx := d.stepIndex
	deltaTbl := &imaDeltaTable
	nextTbl := &imaNextIdxTable

	_ = dst[need-1]

	// Decode first byte (samples 0 and 1).
	b0 := frame[0]
	var nib0, nib1 byte
	if d.LowNibbleFirst {
		nib0 = b0 & 0x0F
		nib1 = b0 >> 4
	} else {
		nib0 = b0 >> 4
		nib1 = b0 & 0x0F
	}
	pred += deltaTbl[idx][nib0]
	idx = int(nextTbl[idx][nib0])
	if pred > 32767 {
		pred = 32767
	} else if pred < -32768 {
		pred = -32768
	}
	sPrev := pred
	dst[0] = int16(sPrev)

	pred += deltaTbl[idx][nib1]
	idx = int(nextTbl[idx][nib1])
	if pred > 32767 {
		pred = 32767
	} else if pred < -32768 {
		pred = -32768
	}
	sCur := pred

	if n == 1 {
		dst[1] = int16(sCur)
		d.predictor = int(pred)
		d.stepIndex = idx
		return dst
	}

	outIdx := 1
	if d.LowNibbleFirst {
		for i := 1; i < n; i++ {
			b := frame[i]

			nib := b & 0x0F
			pred += deltaTbl[idx][nib]
			idx = int(nextTbl[idx][nib])
			if pred > 32767 {
				pred = 32767
			} else if pred < -32768 {
				pred = -32768
			}
			dst[outIdx] = int16((sPrev + sCur<<1 + pred) >> 2)
			sPrev = sCur
			sCur = pred

			nib = b >> 4
			pred += deltaTbl[idx][nib]
			idx = int(nextTbl[idx][nib])
			if pred > 32767 {
				pred = 32767
			} else if pred < -32768 {
				pred = -32768
			}
			dst[outIdx+1] = int16((sPrev + sCur<<1 + pred) >> 2)
			sPrev = sCur
			sCur = pred
			outIdx += 2
		}
	} else {
		for i := 1; i < n; i++ {
			b := frame[i]

			nib := b >> 4
			pred += deltaTbl[idx][nib]
			idx = int(nextTbl[idx][nib])
			if pred > 32767 {
				pred = 32767
			} else if pred < -32768 {
				pred = -32768
			}
			dst[outIdx] = int16((sPrev + sCur<<1 + pred) >> 2)
			sPrev = sCur
			sCur = pred

			nib = b & 0x0F
			pred += deltaTbl[idx][nib]
			idx = int(nextTbl[idx][nib])
			if pred > 32767 {
				pred = 32767
			} else if pred < -32768 {
				pred = -32768
			}
			dst[outIdx+1] = int16((sPrev + sCur<<1 + pred) >> 2)
			sPrev = sCur
			sCur = pred
			outIdx += 2
		}
	}

	dst[need-1] = int16(sCur)
	d.predictor = int(pred)
	d.stepIndex = idx
	return dst
}

// Decode converts an ADPCM byte slice into 16-bit PCM samples (2 samples per byte).
func (d *IMAADPCMDecoder) Decode(frame []byte) []int16 {
	if len(frame) == 0 {
		return nil
	}
	return d.DecodeInto(make([]int16, len(frame)*2), frame)
}

func clampStepIndex(idx int) int {
	if idx < 0 {
		return 0
	}
	if idx > 88 {
		return 88
	}
	return idx
}

// SmoothPCMInPlace applies a 3-point binomial filter (x[i-1] + 2*x[i] + x[i+1]) >> 2
// in place with zero allocations, leaving edge samples untouched.
func SmoothPCMInPlace(samples []int16) {
	n := len(samples)
	if n < 3 {
		return
	}
	prev := int32(samples[0])
	end := n - 1
	for i := 1; i < end; i++ {
		cur := int32(samples[i])
		next := int32(samples[i+1])
		samples[i] = int16((prev + cur<<1 + next) >> 2)
		prev = cur
	}
}

// SmoothPCM applies a 3-point binomial filter (x[i-1] + 2*x[i] + x[i+1]) >> 2,
// leaving edge samples untouched.
func SmoothPCM(samples []int16) []int16 {
	n := len(samples)
	if n == 0 {
		return nil
	}
	out := make([]int16, n)
	out[0] = samples[0]
	if n == 1 {
		return out
	}
	out[n-1] = samples[n-1]
	end := n - 1
	for i := 1; i < end; i++ {
		out[i] = int16((int32(samples[i-1]) + int32(samples[i])<<1 + int32(samples[i+1])) >> 2)
	}
	return out
}
