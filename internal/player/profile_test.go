package player

import (
	"context"
	"math"
	"testing"
	"time"
)

// synth is a decoder of seconds of sound at 44.1 kHz, f giving each moment.
type synth struct {
	n, at int64
	f     func(t float64) float64
}

func newSynth(seconds float64, f func(t float64) float64) *synth {
	return &synth{n: int64(seconds * 44100), f: f}
}

func (s *synth) SampleRate() int { return 44100 }
func (s *synth) Channels() int   { return 2 }
func (s *synth) Len() int64      { return s.n }
func (s *synth) SetPosition(frame int64) error {
	s.at = frame
	return nil
}
func (s *synth) Read(dst []float32) (int, error) {
	k := min(int64(len(dst)/2), s.n-s.at)
	for i := range k {
		v := float32(s.f(float64(s.at+i) / 44100))
		dst[2*i], dst[2*i+1] = v, v
	}
	s.at += k
	return int(2 * k), nil
}

func measureSynth(t *testing.T, s *synth) edge {
	t.Helper()
	m := newEdgeMeter(s.SampleRate(), 0)
	if _, _, err := readEnvelope(context.Background(), s, time.Minute, m); err != nil {
		t.Fatal(err)
	}
	return m.result()
}

// A kick on every beat at 120, the first of each bar a deep thump and the
// others a tick: the tempo, the beats, and the bar's first beat are found.
func TestEdgeBeatsAndBar(t *testing.T) {
	const period = 0.5
	e := measureSynth(t, newSynth(20, func(t float64) float64 {
		n := int(math.Floor(t / period))
		dt := t - float64(n)*period
		if n%4 == 1 {
			// The bar starts on the second beat of the file.
			return 0.8 * math.Exp(-dt*12) * math.Sin(2*math.Pi*55*dt)
		}
		return 0.4 * math.Exp(-dt*60) * math.Sin(2*math.Pi*2000*dt)
	}))
	if math.Abs(e.bpm-120) > 2 {
		t.Fatalf("bpm %v, want 120", e.bpm)
	}
	if len(e.beats) < 20 {
		t.Fatalf("%d beats", len(e.beats))
	}
	if e.bar < 0 {
		t.Fatal("no bar line found")
	}
	// The beat it names falls on a thump: an odd multiple of the period
	// plus whole bars.
	b := e.beats[e.bar].Seconds()
	n := int(math.Round(b / period))
	if n%4 != 1 || math.Abs(b-float64(n)*period) > 0.05 {
		t.Fatalf("bar starts at %.3f s (beat %d), not on a thump", b, n)
	}
}

func chord(freqs ...float64) func(float64) float64 {
	return func(t float64) float64 {
		var v float64
		for _, f := range freqs {
			v += math.Sin(2 * math.Pi * f * t)
		}
		return 0.2 * v
	}
}

// Triads of C major and A minor are heard in their keys.
func TestEdgeKey(t *testing.T) {
	c := measureSynth(t, newSynth(6, chord(130.81, 261.63, 329.63, 392.00)))
	if c.key != 0 || !c.major || c.keyConf <= 0 {
		t.Errorf("C major heard as %d major=%v (%.2f)", c.key, c.major, c.keyConf)
	}
	a := measureSynth(t, newSynth(6, chord(110, 220, 261.63, 329.63)))
	if a.key != 9 || a.major {
		t.Errorf("A minor heard as %d major=%v (%.2f)", a.key, a.major, a.keyConf)
	}
	silent := measureSynth(t, newSynth(2, func(float64) float64 { return 0 }))
	if silent.key != -1 {
		t.Errorf("silence in key %d", silent.key)
	}
}

// The tone's shares follow where the sound is.
func TestEdgeTone(t *testing.T) {
	low := measureSynth(t, newSynth(3, chord(80)))
	if low.tone[0] < 0.9 {
		t.Errorf("80 Hz shares %v", low.tone)
	}
	high := measureSynth(t, newSynth(3, chord(8000)))
	if high.tone[2] < 0.9 {
		t.Errorf("8 kHz shares %v", high.tone)
	}
}

// The end's level, heat and fall come from its envelope.
func TestEndLevelAndSlope(t *testing.T) {
	// 30 s at -12 dB, then falling 3 dB a second to silence: it dies away.
	env := make(envelope, 0, 1000)
	for i := 0; i < 600; i++ {
		env = append(env, -12)
	}
	for v := -12.0; v > -90; v -= 3 * envStep.Seconds() {
		env = append(env, v)
	}
	e, ok := endOf(env, 0, time.Duration(len(env))*envStep)
	if !ok {
		t.Fatal("not measured")
	}
	if e.hot {
		t.Error("a fade-out called hot")
	}
	if e.slope > -1.5 {
		t.Errorf("slope %v dB/s, want about -3", e.slope)
	}
	// Loud to the end, then cut: hot.
	cut := make(envelope, 600)
	for i := range cut {
		cut[i] = -10
	}
	e, _ = endOf(cut, 0, 30*time.Second)
	if !e.hot || math.Abs(e.slope) > 0.5 {
		t.Errorf("a cut end: hot=%v slope=%v", e.hot, e.slope)
	}
}

// A start straight at full level is hot; one that swells is not.
func TestStartHot(t *testing.T) {
	hot := make(envelope, 200)
	for i := range hot {
		hot[i] = -10
	}
	if s, _ := startOf(hot); !s.hot {
		t.Error("a start at full level is not hot")
	}
	swell := make(envelope, 200)
	for i := range swell {
		swell[i] = -50 + min(40, float64(i)*0.5)
	}
	if s, _ := startOf(swell); s.hot {
		t.Error("a swelling start is hot")
	}
}
