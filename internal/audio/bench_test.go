package audio

import "testing"

func BenchmarkGainAndMeter(b *testing.B) {
	samples := make([]int16, 240)
	for i := range samples {
		samples[i] = int16((i*313 - 15000) & 0x7FFF)
	}
	gain := PercentToLinearGain(150)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		floats, _ := ApplyGainAndClamp(samples, gain)
		_, _, _ = ComputeLevels(floats)
	}
}

func BenchmarkRingBufferWriteRead(b *testing.B) {
	rb := NewRingBuffer(DefaultRingCapacity)
	rb.BeginGeneration(1)
	in := make([]float32, 240)
	out := make([]float32, 240)
	for i := range in {
		in[i] = float32(i) / 240.0
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rb.Write(1, in)
		rb.Read(out)
	}
}

func BenchmarkGenerateTestTone(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = GenerateTestTone(SampleRate, 440.0, 1.0, 0.15)
	}
}

type noopBenchEngine struct{}

func (noopBenchEngine) SelectDevice(uint32, bool) error { return nil }
func (noopBenchEngine) SetMonitorEnabled(bool) error    { return nil }
func (noopBenchEngine) Enqueue(s []float32) int         { return len(s) }
func (noopBenchEngine) Flush()                          {}
func (noopBenchEngine) Queued() int                     { return 0 }
func (noopBenchEngine) Close() error                    { return nil }

func BenchmarkBridgeEnqueueVoicePCM(b *testing.B) {
	br := NewBridgeWithOptions(BridgeOptions{
		Engine: noopBenchEngine{},
		ListDevices: func() ([]DeviceInfo, error) {
			return []DeviceInfo{{ID: 1, UID: "MiRemoteV2ch_UID", Name: "MiRemoteV 2ch", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: ChannelMiRemoteV2ch}}, nil
		},
		EnsureUnityVolume: func(uint32) error { return nil },
	})
	defer br.Close()
	br.OnLevelChange(func(LevelSnapshot) {})
	br.BeginVoiceSession(1)

	samples := make([]int16, 240)
	for i := range samples {
		samples[i] = int16(i * 40)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		br.EnqueueVoicePCM(1, samples)
	}
}

func BenchmarkGainAndMeterZeroAlloc(b *testing.B) {
	samples := make([]int16, 240)
	for i := range samples {
		samples[i] = int16((i*313 - 15000) & 0x7FFF)
	}
	gain := PercentToLinearGain(150)
	dst := make([]float32, 240)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst, _, _, _, _ = ApplyGainAndMeterInto(dst, samples, gain)
	}
}

func BenchmarkDefaultTestToneCached(b *testing.B) {
	_ = DefaultTestTone()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = DefaultTestTone()
	}
}
