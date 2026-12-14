package player

import (
	"math"
	"testing"
	"time"
)

func TestKeyRelation(t *testing.T) {
	k := func(key int, major bool) edge { return edge{key: key, major: major, keyConf: 1} }
	for _, c := range []struct {
		name string
		a, b edge
		want keyRel
	}{
		{"same", k(0, true), k(0, true), keyCompatible},
		{"a fifth up", k(0, true), k(7, true), keyCompatible},
		{"a fifth down", k(0, true), k(5, true), keyCompatible},
		{"relative minor", k(0, true), k(9, false), keyCompatible},
		{"relative major", k(9, false), k(0, true), keyCompatible},
		{"two fifths", k(0, true), k(2, true), keyAdjacent},
		{"parallel", k(0, true), k(0, false), keyAdjacent},
		{"a semitone", k(0, true), k(1, true), keyClashing},
		{"a tritone", k(0, false), k(6, false), keyClashing},
		{"a third", k(0, true), k(4, true), keyNeutral},
		{"unsure", k(0, true), edge{key: 1, major: true, keyConf: 0.1}, keyUnknown},
		{"unknown", k(0, true), edge{key: -1}, keyUnknown},
	} {
		if got := keyRelation(c.a, c.b); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMatchTempo(t *testing.T) {
	for _, c := range []struct {
		from, to float64
		want     tempoRel
		bend     bool
	}{
		{120, 120.5, tempoLocked, true}, // heard as one tempo, bent to be one
		{120, 120.1, tempoLocked, false},
		{120, 60, tempoLocked, false}, // half time is the same tempo
		{120, 125, tempoNear, true},
		{120, 132, tempoStretchable, true},
		{120, 145, tempoDrifting, false},
		{120, 160, tempoFar, false},
		{0, 120, tempoUnknown, false},
	} {
		m := matchTempo(c.from, c.to)
		if m.rel != c.want || (m.stretch != 1) != c.bend {
			t.Errorf("%v→%v: %v stretch %v, want %v", c.from, c.to, m.rel, m.stretch, c.want)
		}
	}
}

func TestQuantise(t *testing.T) {
	beat := 500 * time.Millisecond
	for _, c := range []struct {
		d, most, want time.Duration
	}{
		{17 * time.Second, 25 * time.Second, 16 * time.Second}, // 34 beats → two phrases
		{5 * time.Second, 25 * time.Second, 6 * time.Second},   // 10 beats → three bars
		{1300 * time.Millisecond, 25 * time.Second, 1500 * time.Millisecond},
		{16 * time.Second, 10 * time.Second, 8 * time.Second}, // a phrase too long: whole bars under
	} {
		if got := quantise(c.d, beat, c.most); got != c.want {
			t.Errorf("quantise(%v, %v) = %v, want %v", c.d, c.most, got, c.want)
		}
	}
	if got := quantise(7*time.Second, 0, 5*time.Second); got != 5*time.Second {
		t.Errorf("without a beat: %v", got)
	}
}

func TestToneTilt(t *testing.T) {
	got := toneTilt([3]float64{0.4, 0.4, 0.2}, [3]float64{0.4, 0.2, 0.4})
	if math.Abs(got[0]-3) > 0.01 || math.Abs(got[1]+3) > 0.01 {
		t.Errorf("tilt %v, want +3 and -3 (clamped from ±3.01)", got)
	}
	if toneTilt([3]float64{}, [3]float64{1, 1, 1}) != [2]float64{} {
		t.Error("an unknown tone tilted")
	}
}

// beats120 is an edge at 120 beats a minute, its beats from from to to.
func beats120(from, to time.Duration) edge {
	e := edge{bpm: 120, confidence: 0.8, bar: -1, key: -1}
	for b := from; b <= to; b += 500 * time.Millisecond {
		e.beats = append(e.beats, b)
	}
	return e
}

func TestChooseStyle(t *testing.T) {
	sec := time.Second
	hotEnd := songEnd{quiet: 180 * sec, end: 180 * sec, length: 182 * sec, level: -10, hot: true, edge: beats120(150*sec, 180*sec)}
	fading := songEnd{quiet: 170 * sec, end: 180 * sec, length: 182 * sec, level: -20, slope: -4, edge: beats120(150*sec, 180*sec)}
	dying := songEnd{quiet: 176 * sec, end: 180 * sec, length: 182 * sec, level: -18, slope: -0.5}
	hotStart := songStart{hot: true, level: -10}
	softStart := songStart{lead: sec, rise: 3 * sec, level: -20}
	for _, c := range []struct {
		name  string
		e     songEnd
		s     songStart
		known bool
		want  style
	}{
		{"into full level, on a beat", hotEnd, hotStart, true, beatCut},
		{"into full level without a tempo", dying, hotStart, true, bassSwap},
		{"a fade-out", fading, softStart, true, bassSwap},
		{"a dying tail into an intro", dying, softStart, true, tailRide},
		{"hot into soft", hotEnd, softStart, true, bassSwap},
		{"the next unknown", dying, songStart{}, false, bassSwap},
	} {
		got := chooseStyle(c.e, c.s, c.known)
		if got.style != c.want {
			t.Errorf("%s: %v (%s), want %v", c.name, got.style, got.why, c.want)
		}
		if got.scale < leastScale {
			t.Errorf("%s: scale %v under the floor", c.name, got.scale)
		}
	}
	// Tempos too far apart are cut, not overlapped.
	far := songStart{lead: sec, level: -10, edge: edge{bpm: 160, confidence: 0.8, key: -1}}
	if got := chooseStyle(hotEnd, far, true); got.style != beatCut {
		t.Errorf("tempos 33%% apart: %v", got.style)
	}
	// Keys that clash are given less time, never under the floor.
	clash := songStart{lead: sec, level: -20, edge: edge{key: 1, major: true, keyConf: 1}}
	in := hotEnd
	in.edge.key, in.edge.major, in.edge.keyConf = 0, true, 1
	if got := chooseStyle(in, clash, true); got.key != keyClashing || got.scale >= 1 || got.scale < leastScale {
		t.Errorf("clashing keys: %v scale %v", got.key, got.scale)
	}
}

func TestPlanTransition(t *testing.T) {
	sec, ms := time.Second, time.Millisecond
	// At 120, its beats on the half second; a phrase of two is 16 s.
	locked := songEnd{quiet: 176 * sec, end: 180 * sec, length: 182 * sec, level: -18, slope: -0.5, edge: beats120(150*sec, 180*sec)}
	next := songStart{lead: 1200 * ms, rise: 2 * sec, level: -20, edge: beats120(1250*ms, 20*sec)}
	next.edge.bpm = 121 // locked

	tr, ok := planTransition(locked, next, true, 0, false, 120*sec)
	if !ok || tr.style != tailRide {
		t.Fatalf("%+v %v", tr, ok)
	}
	// Two phrases, longer for locked tempos and a tail to ride, at most
	// a quarter of the song or 25 s: 25 s, rounded down to whole bars, of
	// the song ending, which is bent to 121 and heard so much shorter.
	heard := time.Duration(float64(24*sec) * 120 / 121)
	if tr.stretch != 121.0/120 || (tr.out-heard).Abs() > ms || tr.in != tr.out {
		t.Errorf("overlap %v at %v, want %v at %v", tr.out, tr.stretch, heard, 121.0/120)
	}
	// Flush against the end, on a beat.
	if tr.at != 156*sec {
		t.Errorf("at %v, want 156s", tr.at)
	}
	// Past the lead, less a margin, then on a beat of the next song: its
	// beats fall a quarter of a second past the half, the song ending's
	// on it, so it comes in at 1.25 s.
	if tr.skip != 1250*ms {
		t.Errorf("skip %v, want 1.25s", tr.skip)
	}
	if tr.together != 0.5 || !tr.bands || tr.sweep {
		t.Errorf("shape %+v", tr.shape)
	}

	// Not over the last words: the tail after them is the room.
	tr, _ = planTransition(locked, next, true, 172*sec, false, 120*sec)
	if tr.out > 8*sec || tr.at < 172*sec {
		t.Errorf("over the words: at %v for %v", tr.at, tr.out)
	}
	// Words to the end leave the join where it was, as one voice may sing.
	tr, _ = planTransition(locked, next, true, 179800*ms, false, 120*sec)
	if (tr.out - heard).Abs() > ms {
		t.Errorf("words to the end: %v", tr.out)
	}

	// Looked at late: what is left is the room.
	tr, _ = planTransition(locked, next, true, 0, false, 175*sec)
	if tr.at < 175*sec || tr.at+tr.out > 180*sec {
		t.Errorf("late: at %v for %v", tr.at, tr.out)
	}
	// Too late for a join at all: on at the end of the sound.
	tr, _ = planTransition(locked, next, true, 0, false, 179700*ms)
	if tr.style != plainBlend || tr.at != 179800*ms {
		t.Errorf("too late: %+v", tr)
	}

	// A short song is no more than a quarter fade.
	short := locked
	short.quiet, short.end, short.length = 36*sec, 40*sec, 41*sec
	short.edge = beats120(10*sec, 40*sec)
	tr, _ = planTransition(short, next, true, 0, false, 0)
	if tr.out > 10*sec {
		t.Errorf("a 40 s song joins over %v", tr.out)
	}

	// Into a song at full level: cut on the last beat before the end,
	// the next from its sound.
	hot := songStart{lead: 300 * ms, hot: true, level: -10}
	cut := locked
	cut.end = 180200 * ms
	tr, _ = planTransition(cut, hot, true, 0, false, 120*sec)
	if tr.style != beatCut || tr.at != 180*sec-cutFade || tr.out != cutFade || tr.skip != 300*ms {
		t.Errorf("cut: %+v", tr)
	}
	if !tr.echo {
		t.Error("a cut without its echo")
	}

	// On its album, only the silence goes.
	tr, ok = planTransition(locked, next, true, 0, true, 120*sec)
	if !ok || tr.at != 180*sec || tr.out != hardOverlap {
		t.Errorf("album: %+v %v", tr, ok)
	}
	whole := locked
	whole.length = whole.end
	if _, ok := planTransition(whole, next, true, 0, true, 120*sec); ok {
		t.Error("an album song without a gap was joined")
	}
}
