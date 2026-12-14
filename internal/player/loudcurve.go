package player

import (
	"encoding/json"
	"maps"
	"math"
	"os"
	"sync"
	"time"
)

// Curves keeps the short-term loudness measured along tracks.
type Curves struct {
	path string

	mu     sync.Mutex
	known  map[string][]byte
	due    bool
	saveMu sync.Mutex
}

const curveLimit = 3000

// OpenCurves reads the curves kept at path. With path "", they are kept
// only for this run.
func OpenCurves(path string) *Curves {
	c := &Curves{path: path, known: map[string][]byte{}}
	if path == "" {
		return c
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	var kept map[string][]byte
	if json.Unmarshal(b, &kept) != nil {
		return c
	}
	for key, v := range kept {
		if key != "" && len(v) > 0 {
			c.known[key] = v
			if len(c.known) == curveLimit {
				break
			}
		}
	}
	return c
}

func (c *Curves) get(key string) []float32 {
	if c == nil || key == "" {
		return nil
	}
	c.mu.Lock()
	kept := c.known[key]
	c.mu.Unlock()
	if len(kept) == 0 {
		return nil
	}
	curve := make([]float32, len(kept))
	for i, v := range kept {
		curve[i] = loudFloor + float32(v)/2
	}
	return curve
}

// put keeps one byte per second in half-LU steps above loudFloor.
func (c *Curves) put(key string, curve []float32) {
	if c == nil || key == "" || len(curve) == 0 {
		return
	}
	kept := make([]byte, len(curve))
	for i, lufs := range curve {
		kept[i] = byte(min(255, max(0, math.Round(2*(float64(lufs)-loudFloor)))))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.known[key]; !exists && len(c.known) >= curveLimit {
		for k := range c.known {
			delete(c.known, k)
			break
		}
	}
	c.known[key] = kept
	if c.path != "" && !c.due {
		c.due = true
		time.AfterFunc(5*time.Second, c.save)
	}
}

// save writes a snapshot of the curves as base64 strings keyed by track.
func (c *Curves) save() {
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	kept := maps.Clone(c.known)
	c.due = false
	c.mu.Unlock()
	b, err := json.Marshal(kept)
	if err == nil {
		writeLoudnessFile(c.path, b)
	}
}
