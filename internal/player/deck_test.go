package player

import (
	"math"
	"testing"
	"time"
)

// onesDecoder is a decoder of n stereo frames, all 1.
type onesDecoder struct {
	n, at int64
}

func (f *onesDecoder) SampleRate() int { return 1000 }
func (f *onesDecoder) Channels() int   { return 2 }
func (f *onesDecoder) Len() int64      { return f.n }
func (f *onesDecoder) SetPosition(frame int64) error {
	f.at = frame
	return nil
}
func (f *onesDecoder) Read(dst []float32) (int, error) {
	k := min(int64(len(dst)/2), f.n-f.at)
	for i := range 2 * k {
		dst[i] = 1
	}
	f.at += k
	return int(2 * k), nil
}

// The deck's gain follows its curve by frame, whatever is read at once.
func TestDeckShapesByFrame(t *testing.T) {
	d := newDeck(&onesDecoder{n: 1000})
	d.shape(d.frame(100*time.Millisecond), d.frames(200*time.Millisecond), powerOut)
	buf := make([]float32, 2*1000)
	n, _ := d.Read(buf)
	if n != 2000 {
		t.Fatalf("read %d", n)
	}
	for _, c := range []struct {
		frame int
		want  float64
	}{{0, 1}, {99, 1}, {100, 1}, {200, math.Cos(math.Pi / 4)}, {300, 0}, {999, 0}} {
		if g := float64(buf[2*c.frame]); math.Abs(g-c.want) > 1e-6 {
			t.Errorf("frame %d = %v, want %v", c.frame, g, c.want)
		}
	}
}

// A curve set for frames already read starts with the next one read, from
// its beginning: late, but with no step.
func TestDeckLateCurveStartsWhole(t *testing.T) {
	d := newDeck(&onesDecoder{n: 1000})
	buf := make([]float32, 2*500)
	d.Read(buf)
	d.shape(100, 200, powerOut)
	d.Read(buf)
	if buf[0] != 1 {
		t.Fatalf("first frame after a late curve = %v, want 1", buf[0])
	}
	if g := float64(buf[2*100]); math.Abs(g-math.Cos(math.Pi/4)) > 1e-6 {
		t.Fatalf("halfway = %v", g)
	}
}

// Unshaped, and after a seek, frames are as decoded; a seek keeps the curve
// on its frames.
func TestDeckSeekAndUnshape(t *testing.T) {
	d := newDeck(&onesDecoder{n: 1000})
	d.shape(0, 100, powerIn)
	d.SetPosition(500)
	buf := make([]float32, 2*10)
	d.Read(buf)
	if buf[0] != 1 {
		t.Fatalf("past the curve = %v", buf[0])
	}
	d.SetPosition(0)
	d.Read(buf)
	if buf[0] != 0 {
		t.Fatalf("at the curve's start = %v", buf[0])
	}
	d.unshape()
	d.Read(buf)
	if buf[0] != 1 {
		t.Fatalf("unshaped = %v", buf[0])
	}
}
