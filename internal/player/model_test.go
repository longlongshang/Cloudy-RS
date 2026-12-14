package player

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"netease-music-mygo/internal/automix"
)

// modelGrid is a grid as the model hears it: a beat every period seconds
// from first, n of them, every meter-th from the bar-th on starting a bar.
func modelGrid(first, period float64, n, meter, bar int) automix.Grid {
	var g automix.Grid
	for i := range n {
		b := first + float64(i)*period
		g.Beats = append(g.Beats, b)
		if i >= bar && (i-bar)%meter == 0 {
			g.Downbeats = append(g.Downbeats, b)
		}
	}
	return g
}

func TestEdgeFromModel(t *testing.T) {
	e := edge{bpm: 90, confidence: 0.4, bar: 2, key: 3, beats: []time.Duration{time.Second}}
	if !e.fromModel(modelGrid(0.2, 0.5, 40, 4, 1), 150*time.Second) {
		t.Fatal("not taken")
	}
	if !e.model || e.bpm != 120 || e.confidence != 1 || e.meter != 4 || e.bar != 1 || e.key != 3 {
		t.Fatalf("%+v", e)
	}
	if e.beats[0] != 150200*time.Millisecond || e.downbeats[0] != 150700*time.Millisecond || len(e.beats) != 40 {
		t.Errorf("beats %v, downbeats %v", e.beats[:2], e.downbeats[:1])
	}
	// Three in a bar.
	e = edge{}
	e.fromModel(modelGrid(0, 0.4, 30, 3, 0), 0)
	if e.meter != 3 {
		t.Errorf("meter %d", e.meter)
	}
	g, ok := e.barGridNear(5 * time.Second)
	if !ok || g.period != 1200*time.Millisecond || g.offset != 4800*time.Millisecond {
		t.Errorf("bars %+v %v", g, ok)
	}
	// Too few to trust: the estimate stays.
	e = edge{bpm: 90, confidence: 0.4}
	if e.fromModel(modelGrid(0, 0.5, 5, 4, 0), 0) || e.bpm != 90 || e.model {
		t.Errorf("taken: %+v", e)
	}
	// Without bar lines, no bars.
	e = edge{}
	e.fromModel(automix.Grid{Beats: modelGrid(0, 0.5, 20, 4, 0).Beats}, 0)
	if _, ok := e.barGridNear(time.Second); ok || e.bar != -1 {
		t.Errorf("bars from nothing: %+v", e)
	}
}

// A join where the model heard both songs starts on a bar line of the one
// ending, and the next comes in on its own, bar on bar.
func TestPlanOnBarLines(t *testing.T) {
	sec, ms := time.Second, time.Millisecond
	var out edge
	// 120 bpm, its bar lines from 150.2 s on: 150.2, 152.2, ...
	out.fromModel(modelGrid(0.2, 0.5, 60, 4, 0), 150*sec)
	var in edge
	// Its beats from 0.9 s, its first bar line on the second: 1.4 s.
	in.fromModel(modelGrid(0.9, 0.5, 40, 4, 1), 0)
	e := songEnd{quiet: 176 * sec, end: 180 * sec, length: 182 * sec, level: -18, slope: -0.5, edge: out}
	s := songStart{lead: 1200 * ms, rise: 2 * sec, level: -20, edge: in}
	tr, ok := planTransition(e, s, true, 0, false, 120*sec)
	if !ok || tr.style == beatCut || tr.style == plainBlend {
		t.Fatalf("%+v", tr)
	}
	if (tr.at-150200*ms)%(2*sec) != 0 {
		t.Errorf("starts at %v, off the bar lines", tr.at)
	}
	if (tr.skip-1400*ms)%(2*sec) != 0 || tr.skip < 1100*ms {
		t.Errorf("comes in from %v, off its bar lines", tr.skip)
	}

	// Without the model's bar lines, on a beat as before.
	e.edge, s.edge = beats120(150*sec, 180*sec), beats120(1250*ms, 20*sec)
	tr, _ = planTransition(e, s, true, 0, false, 120*sec)
	if tr.at%(500*ms) != 0 {
		t.Errorf("off the beat: %v", tr.at)
	}
}

// The window measured is the one the model hears, at its rate; what it
// heard takes the estimate's place, and where it fails the estimate stays.
func TestMeasureEndHearsWithModel(t *testing.T) {
	ctx := context.Background()
	var got int
	find := func(_ context.Context, mono []float32) (automix.Grid, error) {
		got = len(mono)
		return modelGrid(0.1, 0.5, 50, 4, 0), nil
	}
	d := &shapedDecoder{n: 800000, level: func(s float64) float64 {
		if s > 90 {
			return 0
		}
		return 0.5
	}}
	e, _, ok := measureEnd(ctx, d, find, false)
	if !ok || !e.edge.model || e.edge.bpm != 120 {
		t.Fatalf("%v %+v", ok, e.edge)
	}
	// 30 s at 22050, give or take the filter's edge.
	if want := 30 * automix.BeatRate; got < want-100 || got > want+100 {
		t.Errorf("heard %d samples, want about %d", got, want)
	}
	if e.edge.beats[0] != 70100*time.Millisecond {
		t.Errorf("first beat at %v, not from the window's start", e.edge.beats[0])
	}
	fail := func(context.Context, []float32) (automix.Grid, error) { return automix.Grid{}, errors.New("no") }
	d.pos = 0
	if e, _, ok := measureEnd(ctx, d, fail, false); !ok || e.edge.model {
		t.Errorf("failed model taken: %+v", e.edge)
	}
}

// The model hears beats on frames a fiftieth of a second apart: a song at
// 138 bpm has gaps of 0.42 and 0.44 s, never its own 0.4348. The tempo is
// that of them all, not of the middle gap (136.4), and a beat it missed
// does not move it.
func TestEdgeTempoBetweenFrames(t *testing.T) {
	var g automix.Grid
	for i := range 60 {
		if i == 30 {
			continue // missed
		}
		b := 0.3 + float64(i)*60/138
		g.Beats = append(g.Beats, math.Round(b*50)/50)
	}
	var e edge
	if !e.fromModel(g, 0) {
		t.Fatal("not taken")
	}
	if math.Abs(e.bpm-138)/138 > 0.001 {
		t.Errorf("bpm %.3f, want 138 within 0.1%%", e.bpm)
	}
	// Beats at 250 bpm are hi-hats or nothing: the estimate stays.
	e = edge{bpm: 125, confidence: 0.5}
	if e.fromModel(modelGrid(0, 0.24, 40, 3, 0), 0) || e.model || e.bpm != 125 {
		t.Errorf("250 bpm taken: %+v", e)
	}
}

// A dance track starts on its beat at full level, the kick and the bass: it
// is mixed in over a phrase, not cut into, where the model heard both songs
// in even bars at tempos that meet. Without the model, or a song that
// starts hot without a beat, it is still cut. A song bent to the next one's
// tempo slides there over the bars before the join.
func TestDanceIntroIsMixed(t *testing.T) {
	sec := time.Second
	var out edge
	out.fromModel(modelGrid(0.2, 60.0/138, 120, 4, 0), 150*sec)
	var in edge
	in.fromModel(modelGrid(0.05, 60.0/140, 60, 4, 0), 0)
	e := songEnd{quiet: 205 * sec, end: 206 * sec, length: 207 * sec, level: -12, slope: -0.5, hot: true, edge: out}
	s := songStart{lead: 50 * time.Millisecond, level: -11, hot: true, edge: in}
	c := chooseStyle(e, s, true)
	if c.style != bassSwap || c.tempo.stretch == 1 {
		t.Fatalf("dance intro: %v stretch %v (%s)", c.style, c.tempo.stretch, c.why)
	}
	tr, ok := planTransition(e, s, true, 0, false, 120*sec)
	if !ok || tr.style != bassSwap || tr.out < 10*sec {
		t.Fatalf("%+v", tr)
	}
	if want := glideFor(140.0 / 138); tr.glide != want || want < 2*sec {
		t.Errorf("glide %v, want %v", tr.glide, want)
	}
	// Heard sooner by half what the glide sped up.
	slid := time.Duration(2 * float64(tr.glide) / (1 + 140.0/138))
	if tr.heardAt() != tr.at-tr.glide+slid || tr.heardAt() >= tr.at {
		t.Errorf("heard at %v, at %v", tr.heardAt(), tr.at)
	}
	// Looked at too late to slide all of it, it slides what it can.
	late, _ := planTransition(e, s, true, 0, false, tr.at-armLead-time.Second)
	if late.at == tr.at && late.glide > time.Second {
		t.Errorf("late glide %v", late.glide)
	}

	// No model: still cut.
	plain := s
	plain.edge = edge{bpm: 140, confidence: 0.8, key: -1}
	plainEnd := e
	plainEnd.edge = edge{bpm: 138, confidence: 0.8, key: -1}
	if c := chooseStyle(plainEnd, plain, true); c.style != beatCut {
		t.Errorf("without the model: %v", c.style)
	}
	// Its first beat long after its sound starts: a song, not a DJ intro.
	late2 := s
	late2.edge.beats = append([]time.Duration(nil), s.edge.beats...)
	for i := range late2.edge.beats {
		late2.edge.beats[i] += 3 * sec
	}
	if c := chooseStyle(e, late2, true); c.style != beatCut {
		t.Errorf("first beat 3 s in: %v", c.style)
	}
}

// A cut where the model heard bar lines lands on one, though it is further
// from the end than the last beat.
func TestCutOnBarLine(t *testing.T) {
	sec := time.Second
	var out edge
	// 120 bpm, bar lines every 2 s from 150.2 s.
	out.fromModel(modelGrid(0.2, 0.5, 120, 4, 0), 150*sec)
	e := songEnd{quiet: 209 * sec, end: 210 * sec, length: 211 * sec, level: -12, hot: true, edge: out}
	far := songStart{lead: 0, level: -10, hot: true, edge: edge{bpm: 180, confidence: 0.8, key: -1}}
	tr, ok := planTransition(e, far, true, 0, false, 200*sec)
	if !ok || tr.style != beatCut {
		t.Fatalf("%+v", tr)
	}
	cut := tr.at + tr.out
	if (cut-150200*time.Millisecond)%(2*sec) != 0 || cut < 208*sec {
		t.Errorf("cut at %v, not on the last bar line", cut)
	}
}

// A grid a hair off the next song's bar line does not start it a bar on.
func TestEntryHairOff(t *testing.T) {
	in := grid{offset: 0, period: 2 * time.Second}
	if got := alignEntry(0, in, true, in.period-612, true); got > time.Millisecond {
		t.Fatalf("entry %v, a bar late", got)
	}
	// A phase longer than its bar still lands at the earliest or after.
	if got := alignEntry(time.Second, grid{period: 640 * time.Millisecond}, true, 1620*time.Millisecond, true); got < time.Second {
		t.Fatalf("entry %v, before the earliest", got)
	}
}

// The line through the steady beats lays only the beats near them: beyond,
// where another tempo may have begun, a beat stays where it was heard.
func TestLineOnlyNearItsRun(t *testing.T) {
	e := edge{bpm: 120, confidence: 1, model: true, line: 10 * time.Second, lineEnd: 20 * time.Second, lined: true}
	if got := e.onLine(15*time.Second + 20*time.Millisecond); got != 15*time.Second {
		t.Fatalf("beat in the run at %v, not on the line", got)
	}
	if got := e.onLine(27*time.Second + 20*time.Millisecond); got != 27*time.Second {
		t.Fatalf("beat four bars past the run at %v, not on the line", got)
	}
	if got := e.onLine(40*time.Second + 20*time.Millisecond); got != 40*time.Second+20*time.Millisecond {
		t.Fatalf("beat beyond the run moved to %v", got)
	}
}
