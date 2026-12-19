package rustcore

import (
	"runtime"
	"sync"
)

// Effects mirrors audio::effects::Settings. All fields are values, never
// pointers to Go strings or slices. Spatial is 0 (off), 1 (8D) or 2 (360).
type Effects struct {
	Bands                                              [10]float64
	Bass, Treble, Width, Depth, Vocal, Loudness, Orbit float64
	RoomSize, RoomDamp, RoomWet                        float64
	Spatial                                            uint32
}

var (
	createFX  func(int) uintptr
	freeFX    func(uintptr)
	resetFX   func(uintptr) bool
	processFX func(uintptr, *Effects, bool, []float32) bool
)

// A Processor owns a single Rust stream. Serialize close with reads so a
// decoder released during output teardown cannot use a freed handle.
type Processor struct {
	mu      sync.Mutex
	handle  uintptr
	cleanup runtime.Cleanup
}

func NewProcessor(rate int) *Processor {
	if createFX == nil || rate < 1 || rate > 768000 {
		return nil
	}
	h := createFX(rate)
	if h == 0 {
		return nil
	}
	p := &Processor{handle: h}
	p.cleanup = runtime.AddCleanup(p, freeFX, h)
	return p
}

func (p *Processor) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.handle != 0 {
		p.cleanup.Stop()
		freeFX(p.handle)
		p.handle = 0
	}
}

// Process applies a whole block or leaves it untouched for the Go decoder.
func (p *Processor) Process(c *Effects, glide bool, samples []float32) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer runtime.KeepAlive(p)
	return p.handle != 0 && processFX(p.handle, c, glide, samples)
}

func (p *Processor) Seek() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer runtime.KeepAlive(p)
	return p.handle != 0 && resetFX(p.handle)
}
