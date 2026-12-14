package player

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo/audio"

	"netease-music-mygo/internal/automix"
)

// Where the models are installed, a join hands over voice by voice (#395):
// HTDemucs parts the last 30 s of the song ending and the first 30 of the
// next into drums, bass and vocals, and the other is what is left of the
// song. The stems take the crossfade's place, each changing hands on its
// own as Folia's stem gesture does, with its numbers: the drums swap on a
// bar line near 42% of the join in 6 ms, the bass a bar later, the ending
// song's vocals leave in their last rest before the next one sings (or
// ride a held note out), the next one's come in a bar after the swap, and
// the ending song's other goes out through a high-pass rising from 25 Hz
// to 2.2 kHz. Outside the join, and wherever the stems are not there, the
// song plays whole; a song taken into stems and out again crosses over
// 8 ms.
//
// After Folia's automix (chthollyphile/folia-major, src/services/automix,
// AGPL-3.0, as Cloudy is).

// A StemFinder parts pcm, two channels interleaved at rate, into stems
// written to a file of its own for key, as automix.Analyzer.Stems does.
type StemFinder func(ctx context.Context, key string, pcm []float32, rate int) (automix.Stems, error)

const (
	// stemWait is how long the stems of a window may take to come.
	stemWait = 2 * time.Minute
	// stemFade is how long a song takes to go into its stems and out.
	stemFade = 8 * time.Millisecond
)

// A stemWindow is a stretch of a song parted into stems: from frame from
// of its source, n frames, and the song itself there, pcm.
type stemWindow struct {
	automix.Stems
	from, n int64
	rate    int
	pcm     []float32
}

// covers reports whether the window holds frames from to to.
func (w *stemWindow) covers(from, to int64) bool {
	return w != nil && from >= w.from && to <= w.from+w.n
}

// A stemJob is the parting of a window, on its way: w is known once done
// closes, nil where it failed.
type stemJob struct {
	done chan struct{}
	w    *stemWindow
}

func (j *stemJob) ready() *stemWindow {
	if j == nil {
		return nil
	}
	select {
	case <-j.done:
		return j.w
	default:
		return nil
	}
}

// partWindow parts pcm, frames from from of a song at rate, as find does,
// in the background, once after closes (nil: at once) or modelWait passed:
// the helper does one thing at a time, and the beats are wanted sooner.
func partWindow(ctx context.Context, find StemFinder, key string, pcm []float32, from int64, rate int, after <-chan struct{}) *stemJob {
	j := &stemJob{done: make(chan struct{})}
	go func() {
		defer close(j.done)
		if after != nil {
			select {
			case <-after:
			case <-time.After(modelWait):
			case <-ctx.Done():
				return
			}
		}
		ctx, cancel := context.WithTimeout(ctx, stemWait)
		defer cancel()
		s, err := find(ctx, key, pcm, rate)
		if err == nil && len(s.Vocal) > 0 {
			j.w = &stemWindow{Stems: s, from: from, n: int64(len(pcm) / 2), rate: rate, pcm: pcm}
		}
	}()
	return j
}

// Folia's stem gesture, its numbers as its eleven rounds of listening left
// them (stemGesture.ts). Times are seconds of the join, from its start.
const (
	cellSec       = 0.05 // a step of the envelopes
	restDB        = -30.0
	cutSec        = 0.5
	exitFloorSec  = 0.05
	minRecedeSec  = 1.0
	deepRestDB    = -45.0
	softExitSec   = 1.2
	sustainMinSec = 1.2
	sustainFlatDB = 7.0
	swapTarget    = 0.42
	maxTailBars   = 2
	tailGuardSec  = 0.3
	swapEdgeSec   = 0.006
	// The other goes out through a high-pass rising between these, over
	// sweepEnd of the join.
	sweepFrom, sweepTo = 25.0, 2200.0
	sweepEnd           = 0.92
	sweepQ             = 0.7
	// The next one's other comes in over this, up to the swap.
	otherLead = 1.2
)

// The way the ending song's vocals leave.
type exitKind int

const (
	exitRest    exitKind = iota // in their last rest before the next one sings
	exitRecede                  // turned down to that point, with no rest
	exitRelease                 // a held note sung out, to its end
)

func (k exitKind) String() string {
	return [...]string{"in a rest", "receding", "a held note sung out"}[k]
}

type sustain struct{ from, to, holdDB float64 }

type vocalExit struct {
	from, to float64
	kind     exitKind
	loudDB   float64
	held     *sustain
}

// A handover is when each stem changes hands in a join.
type handover struct {
	swap, bassAt, vocalIn, dueAt float64
	exit                         vocalExit
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

func ratioDB(r float64) float64 { return 20 * math.Log10(max(r, 1e-12)) }

// findSustain is the last note the vocals hold, within sustainFlatDB of
// its peak and over the rest floor for sustainMinSec; nil for none.
func findSustain(vocals, mix []float64) *sustain {
	ref := max(median(mix), 1e-12)
	floor := ref * math.Pow(10, restDB/20)
	band := math.Pow(10, -sustainFlatDB/20)
	need := max(1, int(math.Round(sustainMinSec/cellSec)))
	var held *sustain
	start, peak := -1, 0.0
	for cell := 0; cell <= len(vocals); cell++ {
		level := 0.0
		if cell < len(vocals) {
			level = vocals[cell]
		}
		if start >= 0 && level > floor && level >= peak*band {
			peak = max(peak, level)
			continue
		}
		if start >= 0 && cell-start >= need {
			held = &sustain{from: float64(start) * cellSec, to: float64(cell) * cellSec, holdDB: ratioDB(peak / ref)}
		}
		start = -1
		if level > floor {
			start = cell
		}
		peak = level
	}
	return held
}

// planVocalExit is how the ending song's vocals leave by hardEnd: in their
// last rest from recedeFrom on, over longer the softer it is; or riding a
// held note across hardEnd out, where mayRide; or turned down from
// recedeFrom.
func planVocalExit(vocals, mix []float64, hardEnd, recedeFrom float64, mayRide bool) vocalExit {
	ref := median(mix)
	span := max(1, int(math.Round(cutSec/cellSec)))
	loudAt := func(cell int) float64 {
		peak := 0.0
		for c := cell; c < cell+span; c++ {
			if c >= 0 && c < len(vocals) {
				peak = max(peak, vocals[c])
			}
		}
		return ratioDB(peak / max(ref, 1e-12))
	}
	first := int(math.Round(recedeFrom / cellSec))
	last := int(math.Floor((hardEnd - cutSec) / cellSec))
	lastRest, lastVal := -1, math.Inf(1)
	quiet, quietVal := first, math.Inf(1)
	for cell := first; cell <= last; cell++ {
		v := loudAt(cell)
		if v < quietVal {
			quiet, quietVal = cell, v
		}
		if v <= restDB {
			lastRest, lastVal = cell, v
		}
	}
	if math.IsInf(quietVal, 1) {
		quiet, quietVal = first, loudAt(first)
	}
	best, bestVal := quiet, quietVal
	if lastRest >= 0 {
		best, bestVal = lastRest, lastVal
	}
	at := float64(best) * cellSec
	softness := min(1, max(0, (bestVal-deepRestDB)/(restDB-deepRestDB)))
	exitSec := cutSec + softness*(softExitSec-cutSec)
	held := findSustain(vocals, mix)
	window := float64(len(vocals)) * cellSec
	if mayRide && held != nil && held.from <= hardEnd && held.to > hardEnd && held.to <= window-cellSec {
		return vocalExit{from: held.to, to: min(held.to+cutSec, window), kind: exitRelease, loudDB: bestVal, held: held}
	}
	if lastRest >= 0 {
		return vocalExit{from: at, to: min(at+exitSec, hardEnd), kind: exitRest, loudDB: bestVal, held: held}
	}
	return vocalExit{from: recedeFrom, to: hardEnd, kind: exitRecede, loudDB: bestVal, held: held}
}

// planHandover lays a join of window seconds out: the drums swap on the
// ending song's bar line nearest swapTarget of it, or no more than
// maxTailBars from its end; the bass a bar later; the ending song's
// vocals leave before the next one's come in a bar after the swap. bar
// and inBar are the songs' bars in seconds, 0 for unknown; downbeats are
// the ending song's bar lines in the join; sings is whether the next one
// sings in it.
func planHandover(window, bar, inBar float64, downbeats []float64, vocals, mix []float64, keysClash, sings bool) handover {
	if bar <= 0 {
		bar = window / 4
	}
	target := max(swapTarget*window, window-(1+maxTailBars)*bar)
	swap, found := target, false
	for _, at := range downbeats {
		if at < 1 || at > window-1.5 {
			continue
		}
		if !found || math.Abs(at-target) < math.Abs(swap-target) {
			swap, found = at, true
		}
	}
	bassAt := min(swap+bar, window-tailGuardSec)
	if inBar <= 0 {
		inBar = bar
	}
	entry, hardEnd, recedeFloor, holdUntil := window, window, cutSec, 0.0
	if sings {
		entry = min(window-0.6, swap+inBar)
		hardEnd = min(entry+cutSec, window-0.4)
		recedeFloor = minRecedeSec
		holdUntil = swap
	} else {
		holdUntil = hardEnd - recedeFloor
	}
	recedeFrom := max(exitFloorSec, min(holdUntil, hardEnd-recedeFloor))
	exit := planVocalExit(vocals, mix, hardEnd, recedeFrom, !keysClash)
	vocalIn := entry
	if exit.kind == exitRelease {
		vocalIn = max(entry, min(exit.from-inBar, window-0.6))
	}
	return handover{swap: swap, bassAt: bassAt, vocalIn: vocalIn, dueAt: entry, exit: exit}
}

// rise is 0 before from, 1 after to, a quarter sine between; fall the
// other way, in power.
func rise(from, to, at float64) float64 {
	if at <= from {
		return 0
	}
	if at >= to {
		return 1
	}
	return math.Sin((at - from) / (to - from) * math.Pi / 2)
}

func fall(from, to, at float64) float64 { return math.Cos(rise(from, to, at) * math.Pi / 2) }

// envelopeOf is the level of each cell frames of pcm, two channels
// interleaved: the root mean square of their mean.
func envelopeOf(pcm []float32, cell int) []float64 {
	n := len(pcm) / 2
	out := make([]float64, n/max(cell, 1))
	for c := range out {
		var sum float64
		for i := c * cell; i < (c+1)*cell; i++ {
			m := (float64(pcm[2*i]) + float64(pcm[2*i+1])) / 2
			sum += m * m
		}
		out[c] = math.Sqrt(sum / float64(cell))
	}
	return out
}

// The stems, in the order a plan's gains are.
const (
	stemDrums = iota
	stemBass
	stemOther
	stemVocals
)

// A stemPlan is how a song's stems go through a join of wall seconds,
// from frame from of its source, perSec of its frames a second of the
// join: as h says, the song ending's if out, else the next one's.
type stemPlan struct {
	w      *stemWindow
	from   int64
	perSec float64
	wall   float64
	out    bool
	h      handover
	until  int64    // the frame after which the stems are let go
	build  *buildUp // the build-up to the swap, nil for none
}

// at is the second of the join frame is at.
func (p *stemPlan) at(frame int64) float64 { return float64(frame-p.from) / p.perSec }

// gains are the drums', bass', other's and vocals' gains at frame.
func (p *stemPlan) gains(frame int64) [4]float64 {
	s, h := p.at(frame), p.h
	if p.out {
		g := [4]float64{
			fall(h.swap, h.swap+swapEdgeSec, s),
			fall(h.bassAt, h.bassAt+swapEdgeSec, s),
			fall(p.wall*sweepEnd, p.wall, s),
			fall(h.exit.from, h.exit.to, s),
		}
		if b := p.build; b != nil {
			// What the build-up takes over is not heard as well.
			m := b.mask(s)
			g[stemDrums] *= m
			if b.plan.other {
				g[stemOther] *= m
			}
		}
		return g
	}
	return [4]float64{
		rise(h.swap, h.swap+swapEdgeSec, s),
		rise(h.bassAt, h.bassAt+swapEdgeSec, s),
		rise(max(0, h.swap-otherLead), h.swap, s),
		rise(h.vocalIn, h.vocalIn+cutSec, s),
	}
}

// cutoff is the other's high-pass at frame, 0 for none: rising on the song
// ending from sweepFrom to sweepTo over sweepEnd of the join.
func (p *stemPlan) cutoff(frame int64) float64 {
	if !p.out || frame < p.from || p.wall <= 0 {
		return 0
	}
	u := min(p.at(frame)/(p.wall*sweepEnd), 1)
	return sweepFrom * math.Pow(sweepTo/sweepFrom, u)
}

// A stemLayer takes a song into its stems and out, under its stretch, so
// that the frames it counts are its source's, the stems'.
type stemLayer struct {
	audio.Decoder
	rate float64

	mu   sync.Mutex
	pos  int64
	plan *stemPlan
	f    *os.File
	raw  []byte
	hpf  biquad
	hp   [2]biquadState
	hpAt float64 // the cutoff hp is set to, 0 for none
}

func newStemLayer(d audio.Decoder) *stemLayer {
	return &stemLayer{Decoder: d, rate: float64(d.SampleRate())}
}

// use takes the song into its stems as p says, from where it is, letting
// go of a plan before.
func (l *stemLayer) use(p *stemPlan) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop()
	if p == nil || p.w == nil {
		return
	}
	f, err := os.Open(p.w.Path)
	if err != nil {
		return
	}
	l.plan, l.f = p, f
	l.hp, l.hpAt = [2]biquadState{}, 0
}

// drop lets the plan go; l.mu is held.
func (l *stemLayer) drop() {
	if l.f != nil {
		l.f.Close()
	}
	l.plan, l.f = nil, nil
}

// Close lets the stems go, and the source.
func (l *stemLayer) Close() error {
	l.mu.Lock()
	l.drop()
	l.mu.Unlock()
	if c, ok := l.Decoder.(interface{ Close() error }); ok {
		return c.Close()
	}
	return nil
}

func (l *stemLayer) SetPosition(frame int64) error {
	l.mu.Lock()
	l.pos = frame
	l.hp = [2]biquadState{}
	l.mu.Unlock()
	return l.Decoder.SetPosition(frame)
}

func (l *stemLayer) Read(dst []float32) (int, error) {
	n, err := l.Decoder.Read(dst)
	l.mu.Lock()
	defer l.mu.Unlock()
	frames := int64(n / 2)
	if p := l.plan; p != nil && frames > 0 {
		l.mix(dst[:2*frames], p)
	}
	l.pos += frames
	if p := l.plan; p != nil && l.pos >= p.until {
		l.drop()
	}
	return n, err
}

// toneBlockStems is how many frames the other's high-pass holds a cutoff.
const toneBlockStems = 64

// mix takes what of buf, from l.pos on, lies in the plan's window into
// its stems. The song ending is silent past its window's end, until the
// plan lets go.
func (l *stemLayer) mix(buf []float32, p *stemPlan) {
	frames := int64(len(buf) / 2)
	start, end := l.pos, l.pos+frames
	wEnd := p.w.from + p.w.n
	if p.out {
		for f := max(start, wEnd, p.from); f < min(end, p.until); f++ {
			buf[2*(f-start)], buf[2*(f-start)+1] = 0, 0
		}
	}
	lo, hi := max(start, p.w.from), min(end, wEnd, p.until)
	if lo >= hi {
		return
	}
	need := int(hi-lo) * automix.StemsPerFrame * 2
	if cap(l.raw) < need {
		l.raw = make([]byte, need)
	}
	raw := l.raw[:need]
	if _, err := l.f.ReadAt(raw, (lo-p.w.from)*automix.StemsPerFrame*2); err != nil {
		return
	}
	fade := max(int64(stemFade.Seconds()*l.rate), 1)
	// Into the stems over fade before the plan starts; the next one back
	// out over fade before they end, where all of it is in again. The
	// song ending is not let back: it is gone by its join's end.
	in := max(p.w.from, p.from-fade)
	outEnd := min(wEnd, p.until)
	for f := lo; f < hi; f++ {
		if (f-lo)%toneBlockStems == 0 {
			l.tune(p.cutoff(f))
		}
		k := int(f-lo) * automix.StemsPerFrame * 2
		var s [automix.StemsPerFrame]float64
		for j := range s {
			s[j] = float64(int16(binary.LittleEndian.Uint16(raw[k+2*j:]))) / 32767
		}
		g := p.gains(f)
		w := min(float64(f-in)/float64(fade), 1)
		if !p.out {
			w = min(w, float64(outEnd-f)/float64(fade))
		}
		w = max(w, 0)
		i := 2 * (f - start)
		for c := range 2 {
			mix := float64(buf[i+int64(c)])
			d, b, v := s[c], s[2+c], s[4+c]
			other := mix - d - b - v
			if l.hpAt > 0 {
				other = l.hpf.run(&l.hp[c], other)
			}
			y := g[stemDrums]*d + g[stemBass]*b + g[stemOther]*other + g[stemVocals]*v + p.build.sample(f, c)
			buf[i+int64(c)] = float32(mix + w*(y-mix))
		}
	}
}

// tune sets the other's high-pass to hz, 0 for none.
func (l *stemLayer) tune(hz float64) {
	if hz == l.hpAt {
		return
	}
	if hz <= 0 {
		l.hpAt = 0
		return
	}
	l.hpf, l.hpAt = highPassQ(l.rate, hz, sweepQ), hz
}

// stemSide is one song's side of a join: its window, the frame of its
// source the join starts at, and how many of them a second of it takes.
type stemSide struct {
	w      *stemWindow
	from   int64
	perSec float64
}

// frames is how many of the side's source frames sec seconds take.
func (s stemSide) frames(sec float64) int64 { return int64(math.Round(sec * s.perSec)) }

// planStems is how the stems of the song ending and the next go through a
// join of wall seconds: Folia's handover, with the ending song's bar and
// bar lines in seconds of the join (0, nil for unknown), the next one's
// bar, and whether their keys clash. Nil, nil where either window does not
// hold its side of the join, as Folia, for half a window of stems and then
// silence is worse than the crossfade.
func planStems(out, in stemSide, wall, bar, inBar float64, downbeats []float64, keysClash bool) (o, i *stemPlan, h handover) {
	outN, inN := out.frames(wall), in.frames(wall)
	if out.w == nil || in.w == nil || wall <= 1.5 || outN <= 0 || inN <= 0 ||
		!out.w.covers(out.from, out.from+outN) || !in.w.covers(in.from, in.from+inN) ||
		len(out.w.pcm) < int(2*out.w.n) {
		return nil, nil, h
	}
	// The ending song's vocals and all of it, in cells of the join.
	cell := max(1, int(math.Round(cellSec*out.perSec)))
	vocals := vocalsOf(out.w, out.from, outN, cell)
	if vocals == nil {
		return nil, nil, h
	}
	off := out.from - out.w.from
	mix := envelopeOf(out.w.pcm[2*off:2*(off+outN)], cell)
	// Folia takes the next one to sing in the join unless its stems hear no
	// one and its intro runs past the join, both; with no sections found
	// here, it sings.
	h = planHandover(wall, bar, inBar, downbeats, vocals, mix, keysClash, true)
	fade := max(1, out.frames(stemFade.Seconds()))
	o = &stemPlan{w: out.w, from: out.from, perSec: out.perSec, wall: wall, out: true, h: h, until: out.from + outN + 2*fade}
	i = &stemPlan{w: in.w, from: in.from, perSec: in.perSec, wall: wall, h: h, until: in.from + inN}
	return o, i, h
}

// vocalsOf is the envelope of the vocals in w's file, n frames from frame
// from, in cells; nil where the file cannot be read.
func vocalsOf(w *stemWindow, from, n int64, cell int) []float64 {
	f, err := os.Open(w.Path)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw := make([]byte, n*automix.StemsPerFrame*2)
	if _, err := f.ReadAt(raw, (from-w.from)*automix.StemsPerFrame*2); err != nil {
		return nil
	}
	pcm := make([]float32, 2*n)
	for i := range n {
		for c := range int64(2) {
			k := 2 * (i*automix.StemsPerFrame + 4 + c)
			pcm[2*i+c] = float32(int16(binary.LittleEndian.Uint16(raw[k:]))) / 32767
		}
	}
	return envelopeOf(pcm, cell)
}

// barLines are the ending song's bar lines in the join t, in its seconds,
// and its bar, as the model heard them; nil, 0 where it did not.
func barLines(e songEnd, t *transition, speed float64) ([]float64, float64) {
	span := time.Duration(float64(t.out) * speed) // of the song ending
	bars, ok := e.edge.barGridNear(t.at + span/2)
	if !ok || bars.period <= 0 {
		return nil, 0
	}
	var lines []float64
	k := int(math.Ceil(float64(t.at-bars.offset) / float64(bars.period)))
	for ; ; k++ {
		at := bars.offset + time.Duration(k)*bars.period - t.at
		if at > span {
			break
		}
		if at >= 0 {
			lines = append(lines, at.Seconds()/speed)
		}
	}
	return lines, bars.period.Seconds() / speed
}

// stemsFor takes the song playing into its stems for the join t into n,
// where both windows are parted and the join is one that overlaps, and
// returns how the next one's come in; nil, the join as it was planned.
// The stems take the crossfade's place: the decks stay whole through the
// join, both of it the same length, with no bands, tilt or echo.
func (p *Player) stemsFor(t *transition, n *preload) *stemPlan {
	if p.layer == nil || p.ending == nil || n == nil || t.style == beatCut || t.style == plainBlend {
		return nil
	}
	out, in := p.ending.stems.ready(), n.partedStart()
	if out == nil || in == nil {
		return nil
	}
	speed := t.stretch
	if speed <= 0 {
		speed = 1
	}
	wall := t.out.Seconds()
	lines, bar := barLines(p.ending.v, t, speed)
	var inBar float64
	if start, ok := n.begins(); ok {
		if g, ok := start.edge.barGridNear(t.skip); ok {
			inBar = g.period.Seconds()
		}
	}
	o, i, h := planStems(
		stemSide{w: out, from: int64(math.Round(t.at.Seconds() * float64(out.rate))), perSec: float64(out.rate) * speed},
		stemSide{w: in, from: int64(math.Round(t.skip.Seconds() * float64(in.rate))), perSec: float64(in.rate)},
		wall, bar, inBar, lines, t.key == keyClashing)
	if o == nil {
		return nil
	}
	t.in = t.out
	t.bands, t.sweep, t.echo, t.tilt, t.stems = false, false, false, [2]float64{}, true
	t.why += fmt.Sprintf("; handed over voice by voice: drums at %.1f s, bass at %.1f, vocals out %v at %.1f, in at %.1f",
		h.swap, h.bassAt, h.exit.kind, h.exit.from, h.vocalIn)
	if p.BuildUp != nil && p.BuildUp() {
		lift, hot := math.NaN(), false
		if start, ok := n.begins(); ok {
			lift, hot = start.level-p.ending.v.level, start.hot
		}
		beats := p.ending.v.edge.meter
		if beats <= 0 {
			beats = 4
		}
		if b := buildFor(o, chooseIntensity(hot, lift), bar, beats); b != nil {
			o.build = b
			t.why += "; " + b.plan.reason
		}
	}
	p.layer.use(o)
	return i
}

// stemsOut and stemsIn are the decks' gains through a join the stems
// hand over: whole, the song ending gone at its end.
func stemsOut(u float64) float64 {
	if u >= 1 {
		return 0
	}
	return 1
}

func stemsIn(float64) float64 { return 1 }
