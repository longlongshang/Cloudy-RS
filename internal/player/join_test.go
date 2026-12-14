package player

import (
	"io"
	"math"
	"testing"
	"time"
)

// Held together through the middle, the two songs' power is still that of
// either, all the way across, and they sit at cos(π/4) for the share held.
func TestJoinCurvesHoldEvenPower(t *testing.T) {
	for _, together := range []float64{0, 0.5, 0.55} {
		out, in := joinOut(together), joinIn(together)
		for i := 0; i <= 100; i++ {
			u := float64(i) / 100
			if p := out(u)*out(u) + in(u)*in(u); math.Abs(p-1) > 1e-9 {
				t.Fatalf("together %v at %v: power %v", together, u, p)
			}
		}
		if out(0) != 1 || in(0) != 0 || math.Abs(out(1)) > 1e-9 || math.Abs(in(1)-1) > 1e-9 {
			t.Errorf("together %v: ends %v %v %v %v", together, out(0), in(0), out(1), in(1))
		}
	}
	held := joinOut(0.55)
	for _, u := range []float64{0.25, 0.4, 0.5, 0.6, 0.75} {
		if math.Abs(held(u)-math.Cos(math.Pi/4)) > 1e-9 {
			t.Errorf("held at %v = %v", u, held(u))
		}
	}
	if held(0.1) <= math.Cos(math.Pi/4) || held(0.9) >= math.Cos(math.Pi/4) {
		t.Error("not sliding outside the middle")
	}
}

// The low end changes hands in a narrow window about the crossover, only one
// song holding it at a time; the top of the song ending thins after it; the
// song coming in starts in the other's tone and is its own by the crossover.
func TestJoinTones(t *testing.T) {
	out, in := joinTones(shape{bands: true, sweep: true, tilt: [2]float64{2, -5}})
	if out[1] != nil {
		t.Error("the middle of the song ending is shaped")
	}
	for _, c := range []struct {
		u             float64
		outLow, inLow float64
		outHigh       float64
		inMid, inHigh float64
	}{
		{0, 0, -24, 0, 2, -3},
		{0.25, 0, -24, 0, 1, -1.5},
		{0.43, 0, -24, 0, 2 * (1 - 0.86), -3 * (1 - 0.86)},
		{0.5, -12, -12, 0, 0, 0},
		{0.57, -24, 0, -9 * 0.14 * 0.14, 0, 0},
		{1, -24, 0, -9, 0, 0},
	} {
		got := []float64{out[0](c.u), in[0](c.u), out[2](c.u), in[1](c.u), in[2](c.u)}
		want := []float64{c.outLow, c.inLow, c.outHigh, c.inMid, c.inHigh}
		for i := range got {
			if math.Abs(got[i]-want[i]) > 1e-9 {
				t.Errorf("at %v: %v, want %v", c.u, got, want)
				break
			}
		}
	}
	// A plain blend, or a ride without a sweep, leaves what it does not shape.
	if o, i := joinTones(shape{}); o[0] != nil || o[2] != nil || i[0] != nil || i[1] != nil || i[2] != nil {
		t.Error("a plain blend is shaped")
	}
	if o, _ := joinTones(shape{bands: true}); o[2] != nil {
		t.Error("a ride sweeps its top")
	}
}

// level is the RMS of the left channel of buf from frame from on.
func level(buf []float32, from int) float64 {
	var s float64
	n := 0
	for i := from; 2*i < len(buf); i++ {
		s += float64(buf[2*i]) * float64(buf[2*i])
		n++
	}
	return math.Sqrt(s / float64(n))
}

// readAll reads a deck of tone hz for frames, in blocks as an audio player
// does.
func readTone(d *deck, frames int) []float32 {
	buf := make([]float32, 2*frames)
	for at := 0; at < len(buf); {
		n, _ := d.Read(buf[at:min(len(buf), at+2*512)])
		if n == 0 {
			break
		}
		at += n
	}
	return buf
}

// A low end held down takes a bass line down by its 24 dB and leaves the
// top; a tone flat at its start leaves the sound exactly as it was.
func TestDeckTone(t *testing.T) {
	const rate = 44100
	kill := [3]toneCurve{func(float64) float64 { return -24 }}
	for _, c := range []struct {
		hz   float64
		want float64 // dB
	}{{50, -24}, {8000, 0}} {
		d := newDeck(&tone{hz: c.hz, rate: rate, frames: rate})
		d.join(deckMix{from: 0, n: rate / 2, gain: func(float64) float64 { return 1 }, tones: kill})
		buf := readTone(d, rate)
		got := 20 * math.Log10(level(buf, rate/2)/(0.5/math.Sqrt2))
		if math.Abs(got-c.want) > 1 {
			t.Errorf("%v Hz: %.1f dB, want %v", c.hz, got, c.want)
		}
	}

	src := &tone{hz: 440, rate: rate, frames: rate}
	d := newDeck(&tone{hz: 440, rate: rate, frames: rate})
	d.join(deckMix{from: rate / 2, n: 4410, gain: func(float64) float64 { return 1 }, tones: [3]toneCurve{nil, func(float64) float64 { return 0 }}})
	buf := readTone(d, rate/2)
	want := make([]float32, rate)
	src.Read(want)
	for i := range rate / 2 {
		if buf[2*i] != want[2*i] {
			t.Fatalf("frame %d before a flat join = %v, want %v", i, buf[2*i], want[2*i])
		}
	}
}

// impulse is a decoder of frames, all silent but frame at.
type impulse struct {
	frames, at, pos int64
}

func (p *impulse) SampleRate() int { return 1000 }
func (p *impulse) Channels() int   { return 2 }
func (p *impulse) Len() int64      { return p.frames }
func (p *impulse) SetPosition(f int64) error {
	p.pos = f
	return nil
}
func (p *impulse) Read(dst []float32) (int, error) {
	n := 0
	for ; n+1 < len(dst) && p.pos < p.frames; n += 2 {
		v := float32(0)
		if p.pos == p.at {
			v = 1
		}
		dst[n], dst[n+1] = v, v
		p.pos++
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// Thrown, a song repeats what was fed in a repeat apart, each 0.45 of the
// one before, past the fade that takes it and past its own end, and then
// ends.
func TestDeckThrowRingsOut(t *testing.T) {
	// 1000 frames a second: taken away at 900, the send open from 750; a
	// click at 850, fed at 0.6 of the way, a third of the way open.
	d := newDeck(&impulse{frames: 1000, at: 850})
	d.join(deckMix{from: 800, n: 100, gain: powerOut, repeat: 100 * time.Millisecond})
	var got []float32
	buf := make([]float32, 2*128)
	for range 100 {
		n, err := d.Read(buf)
		got = append(got, buf[:n]...)
		if err == io.EOF {
			break
		}
	}
	frames := len(got) / 2
	if want := 900 + 30 + throwRepeats*100; frames != want {
		t.Fatalf("rang to frame %d, want %d", frames, want)
	}
	send := throwSend * float64(850-750) / 150
	for k := 1; k <= 3; k++ {
		at := 850 + 100*k
		want := send * math.Pow(throwFeedback, float64(k-1))
		if g := float64(got[2*at]); math.Abs(g-want) > 1e-6 {
			t.Errorf("repeat %d at %d = %v, want %v", k, at, g, want)
		}
	}
	if got[2*1000] != 0 || got[2*1050] == 0 {
		t.Errorf("past its end: %v %v", got[2*1000], got[2*1050])
	}
}

// Bent on a frame, a song plays on without a seam, and from there faster:
// it lasts as much less, and what it says it lasts is so.
func TestStretchBendsOnItsFrame(t *testing.T) {
	const rate = 44100
	src := &tone{hz: 220, rate: rate, frames: 4 * rate}
	s := newStretch(src, 1)
	s.SetPosition(0)
	s.bend(rate, 0, 1.1)
	var out []float32
	buf := make([]float32, 2*1000)
	for {
		n, err := s.Read(buf)
		out = append(out, buf[:n]...)
		if err == io.EOF || n == 0 {
			break
		}
	}
	frames := int64(len(out) / 2)
	speed := 1.1
	want := rate + int64(float64(3*rate)/speed)
	if d := frames - want; d < -2*stretchN || d > 2*stretchN {
		t.Errorf("%d frames, want about %d", frames, want)
	}
	if l := s.Len(); l != want {
		t.Errorf("Len %d, want %d", l, want)
	}
	// Up to the bend, as it was.
	for i := range rate {
		if w := float32(0.5 * math.Sin(2*math.Pi*220*float64(i)/rate)); out[2*i] != w {
			t.Fatalf("frame %d = %v, want %v", i, out[2*i], w)
		}
	}
	// No step where it bends, nor after: a 220 Hz wave at 0.5 moves at
	// most 0.016 a frame.
	for i := rate - 10; i < rate+3*stretchN; i++ {
		if d := math.Abs(float64(out[2*i+2] - out[2*i])); d > 0.03 {
			t.Fatalf("a step of %v at frame %d", d, i)
		}
	}
}

// A bend let go of before its frame bends nothing; a seek plays at the
// speed set again.
func TestStretchUnbend(t *testing.T) {
	src := &tone{hz: 220, rate: 1000, frames: 4000}
	s := newStretch(src, 1)
	s.SetPosition(0)
	s.bend(1000, 0, 1.1)
	s.unbend()
	buf := make([]float32, 2*4000)
	n := 0
	for n < len(buf) {
		k, err := s.Read(buf[n:])
		n += k
		if err != nil || k == 0 {
			break
		}
	}
	if n != 2*4000 || s.speed != 1 {
		t.Errorf("unbent: %d frames at %v", n/2, s.speed)
	}
	s.bend(0, 0, 1.1)
	s.SetPosition(100)
	s.bend(0, 0, 1) // as unshape does
	s.Read(buf[:200])
	if s.speed != 1 {
		t.Errorf("after a seek: %v", s.speed)
	}
}

// A join bent onto the next song's tempo is heard as much shorter; one with
// no room for its style is an even fade, not nothing.
func TestPlanTransitionBendsAndFallsBack(t *testing.T) {
	sec, ms := time.Second, time.Millisecond
	locked := songEnd{quiet: 176 * sec, end: 180 * sec, length: 182 * sec, level: -18, slope: -0.5, edge: beats120(150*sec, 180*sec)}
	next := songStart{lead: 1200 * ms, rise: 2 * sec, level: -20, edge: beats120(1250*ms, 20*sec)}
	next.edge.bpm = 126 // 5% faster: near
	tr, _ := planTransition(locked, next, true, 0, false, 120*sec)
	if tr.stretch != 1.05 || tr.beat != 500*ms {
		t.Fatalf("shape %+v", tr.shape)
	}
	if want := time.Duration(float64(180*sec-tr.at) / 1.05); tr.out > want || tr.in != tr.out {
		t.Errorf("bent join over %v from %v, past its end", tr.out, tr.at)
	}

	// Too late for a cut, or under the shortest mix left: on at the end
	// of the sound, the cut's echo not thrown into nothing.
	hot := songStart{lead: 300 * ms, hot: true, level: -10}
	tr, _ = planTransition(locked, hot, true, 0, false, 179990*ms)
	if tr.style != plainBlend || tr.out != hardOverlap || tr.echo {
		t.Errorf("no room for a cut: %+v", tr)
	}
	tr, _ = planTransition(locked, next, true, 0, false, 179500*ms)
	if tr.style != plainBlend || tr.out != hardOverlap {
		t.Errorf("half a second left: %+v", tr)
	}
}

// With room for a fade but not for the join chosen, songs fade evenly up to
// the end of the sound, a cut's echo still thrown.
func TestPlainEndFades(t *testing.T) {
	sec := time.Second
	e := songEnd{quiet: 176 * sec, end: 180 * sec, length: 182 * sec}
	tr := plainEnd(e, shape{style: beatCut, echo: true, together: 0.5, bands: true, stretch: 1.05}, songStart{lead: sec}, true, 170*sec)
	if tr.style != plainBlend || tr.out != plainFade || tr.at+tr.out != 180*sec || !tr.echo {
		t.Errorf("%+v", tr)
	}
	if tr.together != 0 || tr.bands || tr.stretch != 1 {
		t.Errorf("still shaped: %+v", tr.shape)
	}
	tr = plainEnd(e, shape{style: bassSwap, echo: true}, songStart{}, false, 178*sec)
	if tr.out != 2*sec || tr.echo {
		t.Errorf("two seconds left: %+v", tr)
	}
}

// Slid to a speed over a glide, a song passes over as much of itself as the
// glide's mean speed says, then plays on at the speed, without a step.
func TestStretchGlides(t *testing.T) {
	const rate = 44100
	src := &tone{hz: 220, rate: rate, frames: 6 * rate}
	s := newStretch(src, 1)
	s.SetPosition(0)
	s.bend(rate, 2*rate, 1.1)
	var out []float32
	buf := make([]float32, 2*1000)
	for {
		n, err := s.Read(buf)
		out = append(out, buf[:n]...)
		if err == io.EOF || n == 0 {
			break
		}
	}
	// Two seconds heard pass over 2.1 of the song; the 2.9 left take
	// 2.9/1.1.
	want := 3*rate + int64(math.Round(2.9*rate/1.1))
	if d := int64(len(out)/2) - want; d < -2*stretchN || d > 2*stretchN {
		t.Errorf("%d frames, want about %d", len(out)/2, want)
	}
	if d := s.Len() - want; d < -64 || d > 64 {
		t.Errorf("Len %d, want about %d", s.Len(), want)
	}
	for i := rate - 10; i < len(out)/2-1-2*stretchN; i++ {
		if d := math.Abs(float64(out[2*i+2] - out[2*i])); d > 0.03 {
			t.Fatalf("a step of %v at frame %d", d, i)
		}
	}
}
