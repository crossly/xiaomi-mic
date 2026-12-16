package audio

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// DefaultDrainTimeout bounds how long EndVoiceSessionDrain waits for buffered PCM to play out.
	DefaultDrainTimeout = 750 * time.Millisecond

	pumpTargetPrebuffer = 320 // 20ms at 16kHz
	pumpChunkSize       = 160 // 10ms at 16kHz
	pumpInterval        = 5 * time.Millisecond
)

var (
	errToneBlockedByVoice  = errors.New("audio: cannot play test tone while voice stream is active")
	errToneAlreadyPlaying  = errors.New("audio: test tone is already playing")
	errDeviceNotFound      = errors.New("audio: output device not found")
	errEmptyDeviceUID      = errors.New("audio: output device UID is empty")
)

// OutputEngine abstracts the CoreAudio/AVAudioEngine playback sink for unit testing.
type OutputEngine interface {
	SelectDevice(deviceID uint32, isVirtual bool) error
	SetMonitorEnabled(enabled bool) error
	Enqueue(samples []float32) int
	Flush()
	Queued() int
	Close() error
}

// BridgeOptions configures a Bridge instance (optional; defaults use CoreAudio & AVAudioEngine).
type BridgeOptions struct {
	Engine            OutputEngine
	ListDevices       func() ([]DeviceInfo, error)
	EnsureUnityVolume func(deviceID uint32) error
	WatchDevices      func(onChange func()) (stop func())
	RingCapacity      int
}

// Bridge manages CoreAudio device selection, 16kHz float32 gain/metering, test tone generation,
// and the generation-isolated voice drain contract.
type Bridge struct {
	mu                sync.Mutex
	engine            OutputEngine
	listDevices       func() ([]DeviceInfo, error)
	ensureUnityVolume func(deviceID uint32) error
	watchDevices      func(onChange func()) (stop func())
	ring              *RingBuffer

	selectedDevice  *DeviceInfo
	volumePercent   int
	localMonitor    bool
	onLevelChange   func(LevelSnapshot)
	onDevicesChange func()
	stopWatch       func()

	internalRingGen uint64
	voiceStreaming  bool
	voiceGen        uint64
	voiceRingGen    uint64
	clippingCount   uint64

	tonePlaying bool
	toneSeq     uint64
	toneCancel  chan struct{}

	pcmFloatBuf []float32

	kickCh chan struct{}
	stopCh chan struct{}
	wg     sync.WaitGroup
	closed bool
}

// NewBridge creates an audio Bridge backed by macOS CoreAudio and AVAudioEngine.
func NewBridge() *Bridge {
	return NewBridgeWithOptions(BridgeOptions{})
}

// NewBridgeWithOptions creates an audio Bridge with custom dependencies for testing or tuning.
func NewBridgeWithOptions(opts BridgeOptions) *Bridge {
	eng := opts.Engine
	if eng == nil {
		eng = newDefaultOutputEngine()
	}
	lister := opts.ListDevices
	if lister == nil {
		lister = defaultListDevices
	}
	unity := opts.EnsureUnityVolume
	if unity == nil {
		unity = defaultEnsureUnityVolume
	}
	watcher := opts.WatchDevices
	if watcher == nil {
		watcher = defaultWatchDevices
	}
	capSamples := opts.RingCapacity
	if capSamples <= 0 {
		capSamples = DefaultRingCapacity
	}

	b := &Bridge{
		engine:            eng,
		listDevices:       lister,
		ensureUnityVolume: unity,
		watchDevices:      watcher,
		ring:              NewRingBuffer(capSamples),
		volumePercent:     100,
		pcmFloatBuf:       make([]float32, 0, 512),
		kickCh:            make(chan struct{}, 1),
		stopCh:            make(chan struct{}),
	}

	b.wg.Add(1)
	go b.pumpLoop()
	return b
}

// ListDevices enumerates output-capable CoreAudio devices with recommended virtual devices first.
func (b *Bridge) ListDevices() ([]DeviceInfo, error) {
	return b.listDevices()
}

// SelectDevice binds audio output to the CoreAudio device matching uid and enforces
// unity hardware volume when the target is a virtual audio device.
func (b *Bridge) SelectDevice(uid string) error {
	if uid == "" {
		return errEmptyDeviceUID
	}

	devices, err := b.listDevices()
	if err != nil {
		return err
	}

	var found *DeviceInfo
	for i := range devices {
		if devices[i].UID == uid {
			d := devices[i]
			found = &d
			break
		}
	}
	if found == nil {
		return fmt.Errorf("%w: %s", errDeviceNotFound, uid)
	}

	if found.IsVirtual {
		_ = b.ensureUnityVolume(found.ID)
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errors.New("audio: bridge closed")
	}
	monitor := b.localMonitor
	b.mu.Unlock()

	if err := b.engine.SelectDevice(found.ID, found.IsVirtual); err != nil {
		return err
	}
	if err := b.engine.SetMonitorEnabled(monitor); err != nil {
		return err
	}

	b.mu.Lock()
	b.selectedDevice = found
	b.mu.Unlock()
	return nil
}

// SelectedDevice returns a copy of the currently selected output device, or nil if none is selected.
func (b *Bridge) SelectedDevice() *DeviceInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.selectedDevice == nil {
		return nil
	}
	cp := *b.selectedDevice
	return &cp
}

// SetVolumePercent updates the software output gain percentage clamped to [0, 1000].
func (b *Bridge) SetVolumePercent(percent int) {
	p := ClampVolumePercent(percent)
	b.mu.Lock()
	b.volumePercent = p
	b.mu.Unlock()
}

// VolumePercent returns the current software output gain percentage [0, 1000].
func (b *Bridge) VolumePercent() int {
	b.mu.Lock()
	p := b.volumePercent
	b.mu.Unlock()
	return p
}

// SetLocalMonitor enables or disables local monitor loopback when outputting to a virtual device.
func (b *Bridge) SetLocalMonitor(enabled bool) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errors.New("audio: bridge closed")
	}
	b.localMonitor = enabled
	b.mu.Unlock()
	return b.engine.SetMonitorEnabled(enabled)
}

// OnLevelChange registers a callback invoked with live RMS/Peak metering snapshots.
func (b *Bridge) OnLevelChange(fn func(LevelSnapshot)) {
	b.mu.Lock()
	b.onLevelChange = fn
	b.mu.Unlock()
}

// OnDevicesChange registers a callback invoked when CoreAudio output devices change.
// Passing nil unregisters the callback and stops the underlying device watcher.
func (b *Bridge) OnDevicesChange(fn func()) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.onDevicesChange = fn
	needStart := fn != nil && b.stopWatch == nil && b.watchDevices != nil
	var prevStop func()
	if fn == nil && b.stopWatch != nil {
		prevStop = b.stopWatch
		b.stopWatch = nil
	}
	watcher := b.watchDevices
	b.mu.Unlock()

	if prevStop != nil {
		prevStop()
	}
	if !needStart {
		return
	}

	stop := watcher(func() {
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return
		}
		cb := b.onDevicesChange
		b.mu.Unlock()
		if cb != nil {
			cb()
		}
	})

	b.mu.Lock()
	if b.closed || b.onDevicesChange == nil || b.stopWatch != nil {
		b.mu.Unlock()
		if stop != nil {
			stop()
		}
		return
	}
	b.stopWatch = stop
	b.mu.Unlock()
}

// RingBuffer exposes the underlying float32 ring buffer (primarily for diagnostics and tests).
func (b *Bridge) RingBuffer() *RingBuffer {
	return b.ring
}

// BeginVoiceSession starts a new voice audio generation, immediately cancelling any playing test tone.
func (b *Bridge) BeginVoiceSession(gen uint64) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.cancelTestToneLocked()
	b.internalRingGen++
	ringGen := b.internalRingGen
	b.voiceStreaming = true
	b.voiceGen = gen
	b.voiceRingGen = ringGen
	b.clippingCount = 0
	b.ring.BeginGeneration(ringGen)
	b.mu.Unlock()

	b.engine.Flush()
}

// EnqueueVoicePCM applies configured software gain, updates level metering, and queues PCM for playback.
func (b *Bridge) EnqueueVoicePCM(gen uint64, samples []int16) {
	if len(samples) == 0 {
		return
	}

	b.mu.Lock()
	if b.closed || !b.voiceStreaming || b.voiceGen != gen {
		b.mu.Unlock()
		return
	}
	gain := PercentToLinearGain(b.volumePercent)
	ringGen := b.voiceRingGen
	cb := b.onLevelChange
	floats, clips, rmsDB, peakDB, norm := ApplyGainAndMeterInto(b.pcmFloatBuf, samples, gain)
	b.pcmFloatBuf = floats
	b.clippingCount += clips
	totalClips := b.clippingCount
	written := b.ring.Write(ringGen, floats)
	b.mu.Unlock()

	if written > 0 {
		b.kickPump()
	}

	if cb != nil {
		cb(LevelSnapshot{
			RMSdBFS:       rmsDB,
			PeakdBFS:      peakDB,
			Normalized:    norm,
			ClippingCount: totalClips,
			Active:        true,
		})
	}
}

// EndVoiceSessionDrain marks voice input complete and waits up to maxWait (default 750ms)
// for buffered audio to drain cleanly through the output engine without truncating the tail.
func (b *Bridge) EndVoiceSessionDrain(gen uint64, maxWait time.Duration) {
	if maxWait <= 0 {
		maxWait = DefaultDrainTimeout
	}

	b.mu.Lock()
	if b.closed || b.voiceGen != gen {
		b.mu.Unlock()
		return
	}
	b.voiceStreaming = false
	ringGen := b.voiceRingGen
	totalClips := b.clippingCount
	cb := b.onLevelChange
	b.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), maxWait)
	defer cancel()

	_ = b.ring.WaitDrain(ctx, ringGen)

	// Also allow the small C-side prebuffer to finish playing out within the remaining budget.
	for ctx.Err() == nil {
		if b.ring.Generation() != ringGen || b.engine.Queued() == 0 {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(pumpInterval):
		}
	}

	if cb != nil {
		cb(LevelSnapshot{
			RMSdBFS:       minVolumeDB,
			PeakdBFS:      minVolumeDB,
			Normalized:    0,
			ClippingCount: totalClips,
			Active:        false,
		})
	}
}

// ForceStopVoiceSession immediately aborts voice playback and flushes all buffered audio.
func (b *Bridge) ForceStopVoiceSession(gen uint64) {
	b.mu.Lock()
	if b.closed || b.voiceGen != gen {
		b.mu.Unlock()
		return
	}
	b.voiceStreaming = false
	totalClips := b.clippingCount
	cb := b.onLevelChange
	b.ring.Flush()
	b.mu.Unlock()

	b.engine.Flush()

	if cb != nil {
		cb(LevelSnapshot{
			RMSdBFS:       minVolumeDB,
			PeakdBFS:      minVolumeDB,
			Normalized:    0,
			ClippingCount: totalClips,
			Active:        false,
		})
	}
}

// PlayTestTone plays a 440Hz, 1.0s, 0.15 amplitude sine test tone on the selected output device.
// It refuses if voice streaming or another test tone is active, and stops immediately if voice starts.
func (b *Bridge) PlayTestTone() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errors.New("audio: bridge closed")
	}
	if b.voiceStreaming {
		b.mu.Unlock()
		return errToneBlockedByVoice
	}
	if b.tonePlaying {
		b.mu.Unlock()
		return errToneAlreadyPlaying
	}

	b.toneSeq++
	seq := b.toneSeq
	b.internalRingGen++
	ringGen := b.internalRingGen
	cancelCh := make(chan struct{})
	b.toneCancel = cancelCh
	b.tonePlaying = true
	b.clippingCount = 0
	b.ring.BeginGeneration(ringGen)
	b.mu.Unlock()

	b.engine.Flush()

	samples := DefaultTestTone()
	b.wg.Add(1)
	go b.runTestTone(seq, ringGen, samples, cancelCh)
	return nil
}

// StopTestTone cancels any currently playing test tone and flushes buffered samples.
func (b *Bridge) StopTestTone() {
	b.mu.Lock()
	wasPlaying := b.tonePlaying
	b.cancelTestToneLocked()
	if wasPlaying {
		b.ring.Flush()
	}
	cb := b.onLevelChange
	clips := b.clippingCount
	b.mu.Unlock()

	if wasPlaying {
		b.engine.Flush()
		if cb != nil {
			cb(LevelSnapshot{
				RMSdBFS:       minVolumeDB,
				PeakdBFS:      minVolumeDB,
				Normalized:    0,
				ClippingCount: clips,
				Active:        false,
			})
		}
	}
}

// IsTestTonePlaying reports whether the 440Hz test tone is currently active.
func (b *Bridge) IsTestTonePlaying() bool {
	b.mu.Lock()
	playing := b.tonePlaying
	b.mu.Unlock()
	return playing
}

// Close stops active playback, waits for background workers, and closes the output engine.
func (b *Bridge) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	b.voiceStreaming = false
	b.cancelTestToneLocked()
	b.ring.Flush()
	stopWatch := b.stopWatch
	b.stopWatch = nil
	b.onDevicesChange = nil
	close(b.stopCh)
	b.mu.Unlock()

	if stopWatch != nil {
		stopWatch()
	}
	b.wg.Wait()
	b.engine.Flush()
	return b.engine.Close()
}

func (b *Bridge) cancelTestToneLocked() {
	if b.toneCancel != nil {
		close(b.toneCancel)
		b.toneCancel = nil
	}
	b.tonePlaying = false
}

func (b *Bridge) runTestTone(seq uint64, ringGen uint64, samples []int16, cancelCh <-chan struct{}) {
	defer b.wg.Done()

	chunkDur := time.Duration(pumpChunkSize) * time.Second / SampleRate
	ticker := time.NewTicker(chunkDur)
	defer ticker.Stop()

	toneScratch := make([]float32, 0, pumpChunkSize)
	cancelled := false
	for offset := 0; offset < len(samples); offset += pumpChunkSize {
		select {
		case <-cancelCh:
			cancelled = true
		case <-b.stopCh:
			cancelled = true
		default:
		}
		if cancelled {
			break
		}

		end := offset + pumpChunkSize
		if end > len(samples) {
			end = len(samples)
		}
		chunk := samples[offset:end]

		b.mu.Lock()
		if b.closed || !b.tonePlaying || b.toneSeq != seq || b.ring.Generation() != ringGen {
			b.mu.Unlock()
			cancelled = true
			break
		}
		gain := PercentToLinearGain(b.volumePercent)
		cb := b.onLevelChange
		floats, clips, rmsDB, peakDB, norm := ApplyGainAndMeterInto(toneScratch, chunk, gain)
		toneScratch = floats
		b.clippingCount += clips
		totalClips := b.clippingCount
		written := b.ring.Write(ringGen, floats)
		b.mu.Unlock()

		if written > 0 {
			b.kickPump()
		}
		if cb != nil {
			cb(LevelSnapshot{
				RMSdBFS:       rmsDB,
				PeakdBFS:      peakDB,
				Normalized:    norm,
				ClippingCount: totalClips,
				Active:        true,
			})
		}

		if end < len(samples) {
			select {
			case <-cancelCh:
				cancelled = true
			case <-b.stopCh:
				cancelled = true
			case <-ticker.C:
			}
		}
		if cancelled {
			break
		}
	}

	if !cancelled {
		ctx, cancel := context.WithTimeout(context.Background(), DefaultDrainTimeout)
		_ = b.ring.WaitDrain(ctx, ringGen)
		for ctx.Err() == nil {
			select {
			case <-cancelCh:
				cancelled = true
			case <-b.stopCh:
				cancelled = true
			default:
			}
			if cancelled || b.ring.Generation() != ringGen || b.engine.Queued() == 0 {
				break
			}
			select {
			case <-cancelCh:
				cancelled = true
			case <-b.stopCh:
				cancelled = true
			case <-ctx.Done():
			case <-time.After(pumpInterval):
			}
		}
		cancel()
	}

	b.mu.Lock()
	emitInactive := false
	totalClips := b.clippingCount
	cb := b.onLevelChange
	if b.toneSeq == seq && b.tonePlaying {
		b.tonePlaying = false
		b.toneCancel = nil
		emitInactive = true
	}
	b.mu.Unlock()

	if emitInactive && cb != nil {
		cb(LevelSnapshot{
			RMSdBFS:       minVolumeDB,
			PeakdBFS:      minVolumeDB,
			Normalized:    0,
			ClippingCount: totalClips,
			Active:        false,
		})
	}
}

func (b *Bridge) kickPump() {
	select {
	case b.kickCh <- struct{}{}:
	default:
	}
}

func (b *Bridge) pumpLoop() {
	defer b.wg.Done()
	scratch := make([]float32, pumpTargetPrebuffer)
	timer := time.NewTimer(pumpInterval)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	defer timer.Stop()

	for {
		if b.ring.Len() == 0 {
			select {
			case <-b.stopCh:
				return
			case <-b.kickCh:
			}
		}

		for b.ring.Len() > 0 {
			select {
			case <-b.stopCh:
				return
			default:
			}

			queued := b.engine.Queued()
			need := pumpTargetPrebuffer - queued
			if need > 0 {
				if need > len(scratch) {
					need = len(scratch)
				}
				n := b.ring.Read(scratch[:need])
				if n > 0 {
					b.engine.Enqueue(scratch[:n])
				}
			}

			if b.ring.Len() > 0 {
				timer.Reset(pumpInterval)
				select {
				case <-b.stopCh:
					return
				case <-timer.C:
				}
			}
		}
	}
}
