package player

import (
	"fmt"
	"math"
	"time"
)

// How a smart transition is chosen, from what was measured of the two
// songs' edges: which of four kinds of join, and what it becomes in time —
// how long, where it starts, where the next song comes in. Pure: numbers in,
// a plan out, so every choice can be tested and argued with.
//
// The rules and their numbers are Folia's automix (chthollyphile/folia-major,
// src/services/automix: transitionChooser.ts, transitionPlanner.ts and
// musicalTime.ts, AGPL-3.0, as Cloudy is), where each was set by listening.
// Where Cloudy differs it is said: it starts the next song on the frame it
// plans, where Folia waits for a media element, so a cut lands on a beat
// without a beat of silence to wait in.

// A style is a kind of join.
type style int

const (
	// plainBlend is an even crossfade: what is left when nothing is known.
	plainBlend style = iota
	// beatCut cuts the song on a beat, for a next one that starts at full
	// level and has nothing to be faded into.
	beatCut
	// bassSwap overlaps the two, only one holding the low end at a time.
	bassSwap
	// tailRide lets the next song rise out from under a tail dying away.
	tailRide
)

func (s style) String() string {
	return [...]string{"plainBlend", "beatCut", "bassSwap", "tailRide"}[s]
}

// A keyRel is how two keys sit together.
type keyRel int

const (
	keyUnknown keyRel = iota
	keyCompatible
	keyAdjacent
	keyNeutral
	keyClashing
)

func (k keyRel) String() string {
	return [...]string{"unknown", "compatible", "adjacent", "neutral", "clashing"}[k]
}

// leastKeyConf is under what a key is a guess, and not used.
const leastKeyConf = 0.25

// keyRelation is how the key of the end a sits with that of the beginning
// b: the same, a fifth either way or relative major and minor sit together;
// two fifths apart or parallel major and minor are neighbours; a semitone or
// a tritone apart clash. Used to choose how long two songs are heard
// together, never to bend one's pitch to the other.
func keyRelation(a, b edge) keyRel {
	if a.key < 0 || b.key < 0 || a.keyConf < leastKeyConf || b.keyConf < leastKeyConf {
		return keyUnknown
	}
	i := ((b.key-a.key)%12 + 12) % 12
	switch {
	case a.major == b.major && (i == 0 || i == 5 || i == 7):
		return keyCompatible
	case a.major == b.major && (i == 2 || i == 10):
		return keyAdjacent
	case a.major && !b.major && i == 9, !a.major && b.major && i == 3:
		return keyCompatible
	case a.major != b.major && i == 0:
		return keyAdjacent
	case i == 1 || i == 11 || i == 6:
		return keyClashing
	}
	return keyNeutral
}

// A tempoRel is how two tempos sit together: the same; near enough that a
// bend does nothing to hear; far enough to hear, near enough to bend;
// too far to bend but near enough to overlap, the beats walking apart; too
// far to be heard at once at all.
type tempoRel int

const (
	tempoUnknown tempoRel = iota
	tempoLocked
	tempoNear
	tempoStretchable
	tempoDrifting
	tempoFar
)

func (t tempoRel) String() string {
	return [...]string{"unknown", "locked", "near", "stretchable", "drifting", "far"}[t]
}

// How far apart tempos are, as a share, for each relation.
const (
	sameDev    = 0.001 // a twentieth of a beat over a join of 30 s at 120
	lockedDev  = 0.015
	nearDev    = 0.0594 // a semitone, were the pitch to move
	stretchDev = 0.12   // under the harmonic ratios a beat tracker mistakes
	driftDev   = 0.25   // four beats overlapped drift a whole beat
)

// A tempoMatch is how the end of one song and the beginning of the next
// sit in tempo, and the speed the song ending should play at to meet the
// next: it, not the next, is bent, as it has seconds left to be wrong in.
type tempoMatch struct {
	rel     tempoRel
	stretch float64 // 1 for none
	ratio   float64 // the next's tempo over the end's, by octaves into 1/√2 to √2
}

// foldRatio counts half and double time as the same tempo.
func foldRatio(r float64) float64 {
	for r > math.Sqrt2 {
		r /= 2
	}
	for r < 1/math.Sqrt2 {
		r *= 2
	}
	return r
}

func matchTempo(from, to float64) tempoMatch {
	if !(from > 0) || !(to > 0) {
		return tempoMatch{rel: tempoUnknown, stretch: 1, ratio: 1}
	}
	r := foldRatio(to / from)
	m := tempoMatch{stretch: 1, ratio: r}
	switch d := math.Abs(r - 1); {
	case d < lockedDev:
		// Near enough to be heard as one tempo, not to be played as one:
		// 1% apart, a join of twenty seconds walks the beats a third of a
		// beat apart. Bent all the same, unless the same to a thousandth.
		m.rel = tempoLocked
		if d >= sameDev {
			m.stretch = r
		}
	case d <= nearDev:
		m.rel, m.stretch = tempoNear, r
	case d <= stretchDev:
		m.rel, m.stretch = tempoStretchable, r
	case d <= driftDev:
		m.rel = tempoDrifting
	default:
		m.rel = tempoFar
	}
	return m
}

// leastBeatConf is under what an edge's tempo is not trusted, as the
// tempo vote is not (bpm.go's voteSure).
const leastBeatConf = 0.3

// tempo is the edge's tempo, 0 where it beats too unclearly to be known.
func (e edge) tempo() float64 {
	if e.confidence < leastBeatConf {
		return 0
	}
	return e.bpm
}

// mostTilt is how far the next song's middle and top are bent toward the
// sound of the one ending, in dB, at most.
const mostTilt = 3.0

// toneTilt is how much the next song's middle and top are to be raised to
// sound like the end of the one before at first, in dB: none where either
// tone is not known.
func toneTilt(out, in [3]float64) [2]float64 {
	bend := func(b int) float64 {
		if !(out[b] > 0) || !(in[b] > 0) {
			return 0
		}
		return min(max(10*math.Log10(out[b]/in[b]), -mostTilt), mostTilt)
	}
	return [2]float64{bend(1), bend(2)}
}

// Length multipliers, by how the keys sit and how the tempos do, and by
// style. Unknown is never a penalty.
var (
	keyScale   = [...]float64{keyUnknown: 1, keyCompatible: 1, keyAdjacent: 0.85, keyNeutral: 0.7, keyClashing: 0.4}
	tempoScale = [...]float64{tempoUnknown: 1, tempoLocked: 1.3, tempoNear: 1.2, tempoStretchable: 1.1, tempoDrifting: 0.6, tempoFar: 0.5}
	styleScale = [...]float64{plainBlend: 1, beatCut: 1, bassSwap: 1, tailRide: 1.4}
	// How much of a join both songs are held at one level, rather than
	// sliding past each other: what makes it a mix and not a fade.
	together = [...]float64{plainBlend: 0, beatCut: 0, bassSwap: 0.55, tailRide: 0.5}
)

const (
	// A fall steeper than this over a song's last seconds is a fade-out.
	fadeOutSlope = -1.5
	// A lead shorter than this is the file's own silence, not an intro.
	introLead = 300 * time.Millisecond
	// The widest step in level between the two edges that the join is
	// lengthened for, and by at most how much.
	stepCeiling = 12.0
	stepScale   = 0.4
	// How much shorter an overlap into a song at full level is.
	hotStartScale = 0.6
	// Under this the scales multiplied are a cut no one chose: a quarter
	// of a phrase, a bar.
	leastScale = 0.25
)

// A choice is the style of a join and what it is shaped by.
type choice struct {
	style style
	key   keyRel
	tempo tempoMatch
	scale float64    // how much longer than a phrase the join is
	tilt  [2]float64 // the next song's middle and top at first, in dB
	echo  bool       // the song ending is thrown into an echo as it goes
	why   string
}

// djIntro reports whether a song beginning as s, at full level at once, does
// so as a dance track does for a DJ to mix it in: on a beat the model heard
// from its first bar, in bars of an even number of beats, as the song
// ending does, and at a tempo it can be bent to. Its level is the kick and
// the bass, not a chorus: a pop song that opens on one is still cut into.
func djIntro(out edge, s songStart, tempo tempoRel) bool {
	in := s.edge
	if !out.model || !in.model || len(in.beats) == 0 {
		return false
	}
	even := func(m int) bool { return m == 2 || m == 4 }
	if !even(out.meter) || !even(in.meter) {
		return false
	}
	if in.beats[0] > s.lead+introBeat {
		return false
	}
	return tempo == tempoLocked || tempo == tempoNear || tempo == tempoStretchable
}

// introBeat is how soon after its sound a dance track's first beat comes.
const introBeat = time.Second

// chooseStyle chooses how a song that ends as e says goes into one that
// begins as s says, if known: in order, the first rule that holds.
func chooseStyle(e songEnd, s songStart, known bool) choice {
	var in edge
	if known {
		in = s.edge
	}
	c := choice{key: keyRelation(e.edge, in), tempo: matchTempo(e.edge.tempo(), in.tempo())}
	tilt := toneTilt(e.edge.tone, in.tone)
	energy := 1.0
	if known && !math.IsInf(e.level, 0) && !math.IsInf(s.level, 0) {
		step := min(stepCeiling, math.Abs(e.level-s.level))
		energy = 1 + step/stepCeiling*stepScale
	}
	decide := func(st style, why string, extra float64) choice {
		c.style, c.why = st, why
		sc := keyScale[c.key] * styleScale[st] * extra * tempoScale[c.tempo.rel]
		if st != beatCut {
			sc *= energy
		}
		c.scale = max(leastScale, sc)
		if st != beatCut && st != plainBlend {
			c.tilt = tilt
		}
		c.echo = st == beatCut || e.hot
		return c
	}
	beats := e.edge.tempo() > 0
	switch {
	case known && s.hot && djIntro(e.edge, s, c.tempo.rel):
		return decide(bassSwap, "the next song starts on a steady beat at a tempo this one meets, so they are mixed as a DJ would", 1)
	case known && s.hot && beats:
		return decide(beatCut, "the next song starts at full level, so this one is cut on a beat", 1)
	case known && s.hot:
		return decide(bassSwap, "the next song starts at full level, so the overlap is short", hotStartScale)
	case c.tempo.rel == tempoFar && beats:
		return decide(beatCut, fmt.Sprintf("the tempos are %.0f%% apart, so this one is cut", math.Abs(c.tempo.ratio-1)*100), 1)
	case e.slope <= fadeOutSlope:
		return decide(bassSwap, "this song fades out on its own", 1)
	case !e.hot && known && (s.lead > introLead || !s.hot):
		return decide(tailRide, "a tail dying away, and an intro to rise under it", 1)
	}
	return decide(bassSwap, "overlapped, the low end handed over", 1)
}

const (
	// A join lasts a phrase of the song ending, two of sixteen beats, or
	// defaultOverlap without a tempo; at most mostMix, and at least
	// leastMix, under which it is no join.
	phraseBeats    = 32
	defaultOverlap = 5 * time.Second
	mostMix        = 25 * time.Second
	leastMix       = 800 * time.Millisecond
	// A cut is a short fade, not a step, and is looked for in the song's
	// last cutLead.
	cutFade = 40 * time.Millisecond
	cutLead = 1500 * time.Millisecond
	// Under maxTail a song's dying away counts as its end; past it, it is
	// a hidden track or an ambient coda, and is not ridden.
	maxTail = 10 * time.Second
	// The next song starts entryMargin before its sound, not inside it.
	entryMargin = 100 * time.Millisecond
)

// quantise rounds d to whole phrases, bars or beats, the largest that fits
// it, and not over most: the spans music lands on. Unrounded without a beat.
func quantise(d, beat, most time.Duration) time.Duration {
	if beat <= 0 {
		return min(d, most)
	}
	unit := func(beats int) int {
		switch {
		case beats >= 16:
			return 16
		case beats >= 4:
			return 4
		}
		return 1
	}
	want := float64(d) / float64(beat)
	u := unit(int(want))
	beats := int(math.Round(want/float64(u))) * u
	for time.Duration(beats)*beat > most && beats > 1 {
		if n := unit(beats - u); n < u {
			u = n
		}
		beats = max(1, beats-u)
	}
	return time.Duration(max(1, beats)) * beat
}

// A grid is a line every period from offset: an edge's beats.
type grid struct{ offset, period time.Duration }

// gridNear is the beat grid of e, laid on the beat it heard nearest t, where
// its tempo has drifted least from the beats themselves. False without a
// tempo or beats.
func (e edge) gridNear(t time.Duration) (grid, bool) {
	bpm := e.tempo()
	if bpm <= 0 || len(e.beats) == 0 {
		return grid{}, false
	}
	best := e.beats[0]
	for _, b := range e.beats {
		if (b - t).Abs() < (best - t).Abs() {
			best = b
		}
	}
	return grid{offset: e.onLine(best), period: time.Duration(60 / bpm * float64(time.Second))}, true
}

// snap moves t onto the grid's nearest line, where one is within tol.
func (g grid) snap(t, tol time.Duration) time.Duration {
	if g.period <= 0 {
		return t
	}
	n := math.Round(float64(t-g.offset) / float64(g.period))
	line := g.offset + time.Duration(n*float64(g.period))
	if (line-t).Abs() <= tol && line > 0 {
		return line
	}
	return t
}

// phase is how long from t to the grid's next line.
func (g grid) phase(t time.Duration) time.Duration {
	p := (g.offset - t) % g.period
	if p < 0 {
		p += g.period
	}
	return p
}

// alignEntry is where to start the next song, at earliest or after, for a
// beat of it to land on the next beat of the song ending, phase ahead.
func alignEntry(earliest time.Duration, in grid, inOK bool, phase time.Duration, phaseOK bool) time.Duration {
	if !inOK || !phaseOK || in.period <= 0 {
		return earliest
	}
	n := max(0, int(math.Ceil(float64(earliest-in.offset)/float64(in.period))))
	entry := in.offset + time.Duration(n)*in.period - phase
	// A millisecond early is on time: the grids are laid each to its
	// microsecond, and a hair before the earliest is not a bar later.
	for entry < earliest-time.Millisecond {
		entry += in.period
	}
	return max(entry, earliest)
}

// shape is how a planned join is shaped beyond its times.
type shape struct {
	style    style
	key      keyRel
	tempo    tempoRel
	together float64       // the share of the join both are held at one level
	bands    bool          // the low, middle and top cross each on their own
	sweep    bool          // the song ending's top is filtered away as it goes
	tilt     [2]float64    // the next song's middle and top at first, in dB
	echo     bool          // the song ending is thrown into an echo as it goes
	stretch  float64       // the speed the song ending plays at, 1 for none
	glide    time.Duration // of the song ending before at, over which it slides to stretch
	beat     time.Duration // of the song ending, before it is bent; 0 unknown
	stems    bool          // handed over voice by voice, the models' stems
	why      string
}
