package player

import (
	"math"
	"testing"
)

// The intensity starts at half, a hot start and a rise lift it, a fall
// takes it down, and it is always one of the steps.
func TestChooseIntensity(t *testing.T) {
	for _, c := range []struct {
		hot  bool
		lift float64
		want float64
	}{
		{false, math.NaN(), 0.5},
		{true, math.NaN(), 0.75},
		{true, 4, 1},
		{false, 3, 0.75},
		{false, -2, 0.25},
		{false, -5, 0.25},
		{true, -5, 0.25},
		{true, -1.5, 0.5},
	} {
		if got := chooseIntensity(c.hot, c.lift); got != c.want {
			t.Errorf("hot %v, lift %v: %v, want %v", c.hot, c.lift, got, c.want)
		}
	}
}

// A full build is twelve beats before the swap in three levels, each half
// the one before, its slices halving, faster to the end, with a spin back.
func TestPlanExpansion(t *testing.T) {
	p := planExpansion(1, 10, 2, 16, 4) // beats of 0.5 s
	if p == nil {
		t.Fatal("no build")
	}
	if p.from != 4 || p.to != 10 || p.levels != 3 || !p.other || p.spinback != 0.5 {
		t.Fatalf("plan %+v", p)
	}
	if len(p.repeats) != 42 {
		t.Errorf("%d repeats, want 14 a level", len(p.repeats))
	}
	first, last := p.repeats[0], p.repeats[len(p.repeats)-1]
	if first.rate != 1 || math.Abs(last.rate-1.2) > 1e-9 || first.sourceAt != 4 {
		t.Errorf("first %+v, last %+v", first, last)
	}
	end := last.at + last.length
	if math.Abs(end-6) > 1e-9 {
		t.Errorf("the repeats end at %v, want the swap", end)
	}
	// Too little room: shortened to the swap; none under 0.35 s.
	if p = planExpansion(0.25, 0.6, 2, 16, 4); p == nil || p.from != 0 || p.other {
		t.Errorf("shortened: %+v", p)
	}
	if p = planExpansion(0.5, 0.3, 2, 16, 4); p != nil {
		t.Errorf("a build in 0.3 s: %+v", p)
	}
}

// The render loops each slice from its source, its edges faded, and the
// spin back dies away to nothing at the swap.
func TestRenderExpansion(t *testing.T) {
	const rate = 1000.0
	p := planExpansion(1, 10, 2, 16, 4)
	src := make([]float32, 10000)
	for i := range src {
		src[i] = float32(i)
	}
	out := renderExpansion([][]float32{src}, p, rate)
	if len(out[0]) != 6000 {
		t.Fatalf("%d frames, want 6000", len(out[0]))
	}
	// Inside the first repeat, past its fade: the slice from 4 s.
	r := p.repeats[0]
	if got := out[0][10]; got != src[int(math.Round(r.sourceAt*rate))+10] {
		t.Errorf("frame 10: %v", got)
	}
	if out[0][0] != 0 {
		t.Errorf("the first frame %v, want faded in", out[0][0])
	}
	if out[0][5999] != 0 {
		t.Errorf("the spin back ends at %v", out[0][5999])
	}
	// The spin back reads backwards from the swap.
	if a, b := out[0][5500], out[0][5501]; !(a > b) {
		t.Errorf("spin back not backwards: %v then %v", a, b)
	}
}

// Through the layer, the drums the build takes over are gone within it and
// the render plays in their place.
func TestBuildForAndMix(t *testing.T) {
	const rate, n = 8000, 160000
	song, stems, w := stemSong(t, n, rate)
	w.pcm = song
	o := &stemPlan{w: w, from: 0, perSec: rate, wall: 16, out: true, until: n,
		h: handover{swap: 10, bassAt: 12, vocalIn: 12, exit: vocalExit{from: 20, to: 21}}}
	b := buildFor(o, 0.5, 2, 4) // four beats, drums only
	if b == nil || b.plan.from != 8 || b.plan.other || b.at != 64000 {
		t.Fatalf("build %+v", b)
	}
	o.build = b
	out := layerRead(song, rate, o)
	i := int64(70000)
	// Before the swap the ending song is whole but its drums, high-passed
	// other aside: so compare against the song less its drums, plus the
	// render, less the other's change, which is the same either way.
	whole := layerRead(song, rate, &stemPlan{w: w, from: 0, perSec: rate, wall: 16, out: true, until: n, h: o.h})
	want := float64(whole[2*i]) - float64(stems[0][i]) + float64(b.render[0][i-b.at])
	if got := float64(out[2*i]); math.Abs(got-want) > 1e-5 {
		t.Errorf("frame %d: %v, want %v", i, got, want)
	}
	if out[2*1000] != whole[2*1000] {
		t.Error("the build sounds before it starts")
	}
}
