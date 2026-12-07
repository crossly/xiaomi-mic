package ble

import (
	"testing"

	"xiaomi-mic/internal/atvv"
)

func BenchmarkHandleATVVAudioPacket(b *testing.B) {
	mgr := NewManager(Options{Transport: newMockTransport(PowerOn)}, Callbacks{
		OnVoicePCM: func(gen uint64, samples []int16) {},
	})
	defer mgr.Close()

	mgr.mu.Lock()
	mgr.started = true
	mgr.state.Connected = true
	mgr.state.Streaming = true
	mgr.state.Phase = PhaseReady
	mgr.state.PeripheralID = "bench-remote-1"
	mgr.deliveryGeneration = 1
	mgr.mu.Unlock()

	chunks := make([][]byte, 6)
	for i := range chunks {
		chunks[i] = make([]byte, 20)
		for j := range chunks[i] {
			chunks[i][j] = byte((i*41 + j*19 + 3) & 0xFF)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, c := range chunks {
			mgr.handleCharacteristicValue("bench-remote-1", atvv.ServiceUUID, atvv.AudioCharUUID, c, nil)
		}
	}
}
