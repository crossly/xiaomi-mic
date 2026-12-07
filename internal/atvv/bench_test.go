package atvv

import "testing"

func BenchmarkFrameAccumDecodeSmooth(b *testing.B) {
	acc := NewFrameAccumulator(DefaultFrameSize)
	dec := NewIMAADPCMDecoder(false)

	chunks := make([][]byte, 6)
	for i := range chunks {
		chunks[i] = make([]byte, 20)
		for j := range chunks[i] {
			chunks[i][j] = byte((i*37 + j*13 + 7) & 0xFF)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range chunks {
			frames := acc.Push(c)
			for _, f := range frames {
				pcm := dec.Decode(f)
				_ = SmoothPCM(pcm)
			}
		}
	}
}

func BenchmarkFrameAccumDecodeSmoothZeroAlloc(b *testing.B) {
	acc := NewFrameAccumulator(DefaultFrameSize)
	dec := NewIMAADPCMDecoder(false)
	pcmBuf := make([]int16, 0, DefaultFrameSize*2)

	chunks := make([][]byte, 6)
	for i := range chunks {
		chunks[i] = make([]byte, 20)
		for j := range chunks[i] {
			chunks[i][j] = byte((i*37 + j*13 + 7) & 0xFF)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range chunks {
			acc.PushInto(c, func(f []byte) {
				pcmBuf = dec.DecodeInto(pcmBuf, f)
				SmoothPCMInPlace(pcmBuf)
			})
		}
	}
}
