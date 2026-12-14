package player

import (
	"math"
	"time"
)

// What a smart transition does to the sound of the two songs, beyond their
// levels: the shape of the levels themselves, held level through the middle
// of a mix; the low end, the middle and the top of each, crossing at
// moments of their own; and the song ending thrown into an echo as it goes.
// All of it on the frames of each song's deck, as its gain is.
//
// The shapes and numbers are Folia's (chthollyphile/folia-major,
// src/services/automix/signalAnalysis.ts buildCrossfadeCurves and
// buildBandCurves, crossfadeGraph.ts connectAutomixDeck and
// scheduleEchoThrow; AGPL-3.0, as Cloudy is), each set there by listening.
// Folia also dips both 1.5 dB through the middle for headroom; Cloudy's
// mixer has its soft clip while two songs play, and does not.

// The share of a join where the two change places.
const crossover = 0.5

// warp is how far through the change of places a join is at u of it: the
// two slide from 0 to a half, are held there both at cos(π/4) for the share
// together of it about the crossover, then slide on to 1. Held, their power
// together is still that of either: a mix is not louder than a fade, only
// shaped otherwise. At together 0 it is u.
func warp(u, together float64) float64 {
	held := min(max(together, 0), 0.8)
	lead := crossover * (1 - held)
	trail := crossover + (1-crossover)*held
	switch {
	case u <= lead:
		return u / max(1e-3, lead) * 0.5
	case u >= trail:
		return 0.5 + (u-trail)/max(1e-3, 1-trail)*0.5
	}
	return 0.5
}

// joinOut and joinIn are the levels of the song ending and the one coming
// in, through a join held together for the share together of it.
func joinOut(together float64) func(float64) float64 {
	if together <= 0 {
		return powerOut
	}
	return func(u float64) float64 { return math.Cos(warp(u, together) * math.Pi / 2) }
}

func joinIn(together float64) func(float64) float64 {
	if together <= 0 {
		return powerIn
	}
	return func(u float64) float64 { return math.Sin(warp(u, together) * math.Pi / 2) }
}

// The three regions of the sound are parted where the edges' tone is
// measured (profile.go's toneLow and toneHigh): a low shelf, a wide bell
// between, a high shelf.
const (
	toneMid = 1000.0 // √(250·4000)
	toneQ   = 0.8    // over two octaves: a lean of the whole, not a filter heard
)

const (
	// How far down a song's low end goes while the other has it.
	bassKill = 24.0
	// How much of its top the song ending loses as it goes.
	sweepHigh = 9.0
	// The share of a join the low end takes to change hands.
	bassWidth = 0.12
)

// A toneCurve is how many dB a region is lifted at u of a join.
type toneCurve func(u float64) float64

// joinTones are the curves of the three regions, low, middle and top, of
// the song ending and of the one coming in, for a join shaped as m says:
// nil for a region left as it is.
func joinTones(m shape) (out, in [3]toneCurve) {
	width := max(0.02, min(bassWidth, crossover, 1-crossover))
	handover := func(u float64) float64 { return min(max((u-(crossover-width/2))/width, 0), 1) }
	if m.bands {
		// The low end changes hands at a stroke: below 250 Hz two bass
		// lines only double, beat against each other and cancel.
		out[0] = func(u float64) float64 { return -bassKill * handover(u) }
		in[0] = func(u float64) float64 { return -bassKill * (1 - handover(u)) }
	}
	if m.sweep {
		// The top thins out as the song goes, after the crossover: pulled
		// away, not only turned down, and its cymbals out of the way.
		out[2] = func(u float64) float64 {
			l := min(max((u-crossover)/max(1e-3, 1-crossover), 0), 1)
			return -sweepHigh * l * l
		}
	}
	// The song coming in starts in the tone of the one ending, and is its
	// own by the crossover.
	for b, db := range m.tilt {
		if db = min(max(db, -mostTilt), mostTilt); db != 0 {
			in[b+1] = func(u float64) float64 { return db * min(max(1-u/max(1e-3, crossover), 0), 1) }
		}
	}
	return out, in
}

// toneBlock is how many frames apart a tone's filters are tuned again.
const toneBlock = 64

// A bandTone is the three regions of a deck lifted or cut along curves over the
// frames of a join, from from for n.
type bandTone struct {
	from, n int64
	db      [3]toneCurve
	rate    float64
	f       [3]biquad
	s       [3][2]biquadState
	flat    int64 // from this frame on the curves are flat for good, and the filters left out
}

func newTone(rate float64, from, n int64, db [3]toneCurve) *bandTone {
	t := &bandTone{from: from, n: n, db: db, rate: rate, flat: math.MaxInt64}
	settled := true
	for _, c := range db {
		if c != nil && c(1) != 0 {
			settled = false
		}
	}
	if settled {
		// What is left of a filter that came back to 0 dB rings out in a
		// tenth of a second.
		t.flat = from + n + int64(rate/10)
	}
	return t
}

// tune sets the filters for frame.
func (t *bandTone) tune(frame int64) {
	u := 1.0
	if t.n > 0 {
		u = min(max(float64(frame-t.from)/float64(t.n), 0), 1)
	} else if frame < t.from {
		u = 0
	}
	at := func(b int) float64 {
		if t.db[b] == nil {
			return 0
		}
		return t.db[b](u)
	}
	t.f[0] = shelfLow(t.rate, toneLow, at(0))
	t.f[1] = bell(t.rate, toneMid, at(1), toneQ)
	t.f[2] = shelfHigh(t.rate, toneHigh, at(2))
}

// quiet reports whether the tone leaves frames from frame on for n as they
// are: before a join that starts flat, or long after one that ends so.
func (t *bandTone) quiet(frame int64, n int) bool {
	if frame >= t.flat {
		return true
	}
	if frame+int64(n) > t.from {
		return false
	}
	for _, c := range t.db {
		if c != nil && c(0) != 0 {
			return false
		}
	}
	// Its filters start from silence at the join, where flat they pass
	// the sound exactly as it is.
	return true
}

// run filters the stereo frames of buf, the first being frame.
func (t *bandTone) run(buf []float32, frame int64) {
	frames := len(buf) / 2
	if t.quiet(frame, frames) {
		return
	}
	for i := 0; i < frames; {
		f := frame + int64(i)
		t.tune(f)
		end := min(frames, i+toneBlock-int(((f-t.from)%toneBlock+toneBlock)%toneBlock))
		for ; i < end; i++ {
			for c := range 2 {
				x := float64(buf[2*i+c])
				for b := range 3 {
					x = t.f[b].run(&t.s[b][c], x)
				}
				buf[2*i+c] = float32(x)
			}
		}
	}
}

const (
	// How much of each repeat of a throw survives into the next: four or
	// five heard, then gone.
	throwFeedback = 0.45
	// How much of the song is fed in, at most.
	throwSend = 0.6
	// How long the send takes to open, up to the moment the song is taken
	// away, and to shut after.
	throwOpen  = 150 * time.Millisecond
	throwShut  = 30 * time.Millisecond
	throwDelay = 250 * time.Millisecond // without a tempo: an eighth at 120
	// How many repeats a throw rings for: 0.45⁹ is under -60 dB.
	throwRepeats = 9
)

// throwRepeat is how long apart a throw's repeats are, for a song beat
// apart: half a beat, so they land on its grid.
func throwRepeat(beat time.Duration) time.Duration {
	if beat <= 0 {
		return throwDelay
	}
	return min(time.Second, max(80*time.Millisecond, beat/2))
}

// A throw is a deck's song thrown into a delay as it is taken away at
// frame at: fed from before its fade, so what is thrown outlives the fade
// that takes it, and rings on past its end. A cut so lands as a choice, the
// next song coming in under its echo rather than into a hole.
type throw struct {
	open, at, shut int64
	line           []float32 // stereo frames of a repeat
	i              int
	rung           int64 // the frame after which nothing is left in the line
}

func newThrow(rate float64, at int64, repeat time.Duration) *throw {
	d := max(1, int(math.Round(repeat.Seconds()*rate)))
	t := &throw{
		open: max(0, at-int64(throwOpen.Seconds()*rate)),
		at:   at,
		shut: at + int64(throwShut.Seconds()*rate),
		line: make([]float32, 2*d),
	}
	t.rung = t.shut + int64(throwRepeats*d)
	return t
}

// send is how much of the song is fed in at frame.
func (t *throw) send(frame int64) float32 {
	switch {
	case frame < t.open || frame >= t.shut:
		return 0
	case frame < t.at:
		return throwSend * float32(frame-t.open) / float32(max(1, t.at-t.open))
	}
	return throwSend * (1 - float32(frame-t.at)/float32(max(1, t.shut-t.at)))
}

// active reports whether the throw has anything to do from frame on.
func (t *throw) active(frame int64, n int) bool {
	return frame+int64(n) > t.open && frame < t.rung
}

// run adds the line to out, the deck's frames after its fade, and feeds it
// pre, the same before, the first being frame.
func (t *throw) run(out, pre []float32, frame int64) {
	if !t.active(frame, len(out)/2) {
		return
	}
	for i := range len(out) / 2 {
		s := t.send(frame + int64(i))
		for c := range 2 {
			d := t.line[2*t.i+c]
			out[2*i+c] += d
			t.line[2*t.i+c] = pre[2*i+c]*s + d*throwFeedback
		}
		if t.i++; 2*t.i == len(t.line) {
			t.i = 0
		}
	}
}
