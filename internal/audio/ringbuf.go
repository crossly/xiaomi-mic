package audio

import (
	"context"
	"sync"
)

// DefaultRingCapacity holds ~2.048 seconds of 16kHz mono audio (32768 samples).
const DefaultRingCapacity = 32768

// RingBuffer is a thread-safe circular float32 buffer with generation isolation and drain signaling.
type RingBuffer struct {
	mu       sync.Mutex
	buf      []float32
	cap      int
	mask     int // non-zero when cap is a power of 2
	readPos  int
	writePos int
	count    int
	gen      uint64
	waiters  int
	notifyCh chan struct{}
}

// NewRingBuffer creates a RingBuffer with the given sample capacity (defaults to 32768 if <= 0).
func NewRingBuffer(capacity int) *RingBuffer {
	if capacity <= 0 {
		capacity = DefaultRingCapacity
	}
	mask := 0
	if capacity&(capacity-1) == 0 {
		mask = capacity - 1
	}
	return &RingBuffer{
		buf:  make([]float32, capacity),
		cap:  capacity,
		mask: mask,
	}
}

func (r *RingBuffer) advance(pos, delta int) int {
	pos += delta
	if r.mask != 0 {
		return pos & r.mask
	}
	if pos >= r.cap {
		return pos % r.cap
	}
	return pos
}

// Cap returns the fixed sample capacity of the ring buffer.
func (r *RingBuffer) Cap() int {
	return r.cap
}

// Generation returns the active stream generation ID.
func (r *RingBuffer) Generation() uint64 {
	r.mu.Lock()
	g := r.gen
	r.mu.Unlock()
	return g
}

// BeginGeneration resets buffered audio, activates gen, and wakes any prior drain waiters.
func (r *RingBuffer) BeginGeneration(gen uint64) {
	r.mu.Lock()
	r.gen = gen
	r.readPos = 0
	r.writePos = 0
	r.count = 0
	r.signalLocked()
	r.mu.Unlock()
}

// Write appends samples belonging to gen. Samples for non-matching generations are ignored.
// If samples exceed available space, the oldest buffered samples are dropped to keep latency bounded.
func (r *RingBuffer) Write(gen uint64, samples []float32) int {
	if len(samples) == 0 {
		return 0
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if gen != r.gen {
		return 0
	}

	// If incoming chunk alone exceeds capacity, keep only the newest cap samples.
	if len(samples) >= r.cap {
		samples = samples[len(samples)-r.cap:]
		copy(r.buf, samples)
		r.readPos = 0
		r.writePos = 0
		r.count = r.cap
		return r.cap
	}

	// Drop oldest samples if buffer would overflow.
	overflow := r.count + len(samples) - r.cap
	if overflow > 0 {
		r.readPos = r.advance(r.readPos, overflow)
		r.count -= overflow
	}

	first := r.cap - r.writePos
	if first > len(samples) {
		first = len(samples)
	}
	copy(r.buf[r.writePos:r.writePos+first], samples[:first])
	rem := len(samples) - first
	if rem > 0 {
		copy(r.buf[0:rem], samples[first:])
	}
	r.writePos = r.advance(r.writePos, len(samples))
	r.count += len(samples)
	return len(samples)
}

// Read consumes up to len(dst) samples into dst and returns the count read.
func (r *RingBuffer) Read(dst []float32) int {
	if len(dst) == 0 {
		return 0
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	n := len(dst)
	if n > r.count {
		n = r.count
	}
	if n == 0 {
		return 0
	}

	first := r.cap - r.readPos
	if first > n {
		first = n
	}
	copy(dst[:first], r.buf[r.readPos:r.readPos+first])
	rem := n - first
	if rem > 0 {
		copy(dst[first:n], r.buf[0:rem])
	}
	r.readPos = r.advance(r.readPos, n)
	r.count -= n
	if r.count == 0 && r.waiters > 0 {
		r.signalLocked()
	}
	return n
}

// Len returns the number of samples currently buffered.
func (r *RingBuffer) Len() int {
	r.mu.Lock()
	n := r.count
	r.mu.Unlock()
	return n
}

// Flush immediately clears all buffered samples and wakes any WaitDrain callers.
func (r *RingBuffer) Flush() {
	r.mu.Lock()
	r.readPos = 0
	r.writePos = 0
	r.count = 0
	r.signalLocked()
	r.mu.Unlock()
}

// WaitDrain blocks until all buffered samples for gen are consumed, gen is superseded/flushed,
// or ctx is canceled/expires.
func (r *RingBuffer) WaitDrain(ctx context.Context, gen uint64) error {
	for {
		r.mu.Lock()
		if r.gen != gen || r.count == 0 {
			r.mu.Unlock()
			return nil
		}
		if r.notifyCh == nil {
			r.notifyCh = make(chan struct{})
		}
		ch := r.notifyCh
		r.waiters++
		r.mu.Unlock()

		var err error
		select {
		case <-ch:
		case <-ctx.Done():
			err = ctx.Err()
		}

		r.mu.Lock()
		r.waiters--
		r.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

func (r *RingBuffer) signalLocked() {
	if r.notifyCh != nil {
		close(r.notifyCh)
		r.notifyCh = nil
	}
}
