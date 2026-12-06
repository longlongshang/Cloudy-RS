package player

import (
	"math"
	"sort"
	"sync"
	"time"

	"netease-music-mygo/internal/beat"
)

// The tempo of what plays, heard by the beat follower of internal/beat: the
// onsets of forty bands of pitch, autocorrelated for the tempo, then placed
// by the dynamic programme of Ellis 2007 ("Beat Tracking by Dynamic
// Programming"). It follows what plays rather than the whole song, so it
// answers a few seconds in, and again where a seek lands.

const (
	// hearAll is how much sound a look at the tempo hears. Longer than the
	// follower's six seconds: more onsets to line up, so a beat and a half
	// passes for a beat less often.
	hearAll = 8 * time.Second
	// slowest and fastest bound the tempo looked for. Higher than the
	// follower's 180 so that drum and bass at 178 is an answer of its own
	// rather than half of something.
	slowest, fastest = 60.0, 250.0
)

// follow writes the frames decoded, interleaved stereo, from frame at, to the
// beat follower, making it the first time, and holds what it says. Frames
// that do not follow on from the last ones written (the analysis was off
// between) start it over: its clock counts the frames written to it.
func (s *spectrum) follow(frames []float32, at int64) {
	s.beatMu.Lock()
	defer s.beatMu.Unlock()
	if s.live != nil && at != s.liveNext {
		s.dropLive()
	}
	if s.live == nil {
		s.live = beat.NewLive(s.rate)
		s.live.Hear = hearAll
		s.live.MinBPM, s.live.MaxBPM = slowest, fastest
		s.liveFrom = at
		s.vote.sampledAt = float64(at)/float64(s.rate) - voteEvery
	}
	s.liveNext = at + int64(len(frames)/2)
	for _, b := range s.live.Write(frames) {
		s.beats.add(s.liveFrom + int64(math.Round(b.Seconds()*float64(s.rate))))
	}
	now := float64(at) / float64(s.rate)
	if now-s.vote.sampledAt >= voteEvery {
		s.vote.sampledAt = now
		s.vote.step(now, s.live.BPM(), s.live.Confidence())
	}
	// Published for the pane, which reads them every frame without the lock.
	s.bpmVal.Store(math.Float64bits(s.vote.shown))
	s.bpmConf.Store(math.Float64bits(s.live.Confidence()))
}

// forget drops what the beat follower heard, as on a seek or another song: it
// was of another place.
func (s *spectrum) forget() {
	s.beatMu.Lock()
	s.dropLive()
	s.beatMu.Unlock()
}

// dropLive is forget, with beatMu held.
func (s *spectrum) dropLive() {
	s.live = nil
	s.vote = tempoVote{}
	s.beats.clear()
	s.bpmVal.Store(0)
	s.bpmConf.Store(0)
}

// beatRing is the frames the last beats fell on, the decoder's frames, which
// run ahead of what is heard. It has a lock of its own so that the pane,
// reading it every frame, never waits on the follower.
type beatRing struct {
	mu sync.Mutex
	at [16]int64
	n  int // beats added since the last clear
}

func (r *beatRing) add(frame int64) {
	r.mu.Lock()
	r.at[r.n%len(r.at)] = frame
	r.n++
	r.mu.Unlock()
}

func (r *beatRing) clear() {
	r.mu.Lock()
	r.n = 0
	r.mu.Unlock()
}

// before is the last beat at or before frame, false where none is kept.
func (r *beatRing) before(frame int64) (int64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	best, ok := int64(0), false
	for i := max(0, r.n-len(r.at)); i < r.n; i++ {
		if b := r.at[i%len(r.at)]; b <= frame && (!ok || b > best) {
			best, ok = b, true
		}
	}
	return best, ok
}

// AnalysisBPM returns the tempo the analysis hears in what plays, in beats a
// minute, and how clearly the follower hears a beat now, from 0 to 1: false
// until it hears one.
func (p *Player) AnalysisBPM() (bpm, confidence float64, ok bool) {
	if p.stream == nil {
		return 0, 0, false
	}
	_, spec := p.stream.source()
	if spec == nil {
		return 0, 0, false
	}
	return spec.tempo()
}

// tempo is the tempo shown, how clearly it is heard, and whether there is one.
func (s *spectrum) tempo() (bpm, confidence float64, ok bool) {
	bpm = math.Float64frombits(s.bpmVal.Load())
	return bpm, math.Float64frombits(s.bpmConf.Load()), bpm > 0
}

// AnalysisSinceBeat returns how long ago the last beat the follower heard
// fell, in what is heard now rather than what is decoded (that runs about a
// second ahead), false where it heard none lately, or nothing plays.
func (p *Player) AnalysisSinceBeat() (time.Duration, bool) {
	if p.stream == nil || !p.playing {
		return 0, false
	}
	_, spec := p.stream.source()
	if spec == nil {
		return 0, false
	}
	rate := float64(p.stream.SampleRate())
	pos := int64(p.Position().Seconds() * rate)
	b, ok := spec.beats.before(pos)
	if !ok {
		return 0, false
	}
	return time.Duration(float64(pos-b) / rate * float64(time.Second)), true
}

// How the follower's readings are held.
const (
	// voteSpan is how much of the recent readings are kept, and voteEvery the
	// seconds of sound between them.
	voteSpan  = 12.0
	voteEvery = 0.25
	// voteCap is the readings kept: the span, at the pace they come.
	voteCap = int(voteSpan / voteEvery)
	// voteSure is how clear a reading has to be to be counted: below it the
	// sound is a break, or has no beat in it.
	voteSure = 0.30
	// voteNear is how close a ratio has to be to a metrical relative.
	voteNear = 0.025
	// The shares a class of reading has to fill, in readings and seconds, and
	// how clear they have to be, before the tempo shown moves.
	fastNeed, fastFor, fastSure    = 10, 2.5, 0.40
	slowNeed, slowFor, slowSure    = 36, 9.0, 0.45
	otherNeed, otherFor, otherSure = 24, 6.0, 0.50
	// slowQuiet is how long the pulse shown has to go unheard before a slower
	// reading may take it: a break in the phrase is not a change of tempo.
	slowQuiet = 6.0
)

// voteSample is one reading: what the follower said, at which second of the
// sound, and how clearly.
type voteSample struct {
	at, bpm, conf float64
}

// tempoVote is the tempo shown, and the readings it is shown from.
//
// The follower alternates its readings, a beat and a beat and a half from one
// look to the next, and answers at half or two thirds of the real tempo where
// the drums thin out or the onsets fit both: one reading says little. So a
// class of reading has to fill a share of the last twelve seconds of them
// before the tempo shown moves, and the class of the pulse heard slower has to
// wait longer still, and only while the pulse shown has gone quiet — the sound
// alone cannot say which metrical level is the beat, so moving up is quick and
// moving down is slow.
type tempoVote struct {
	shown     float64
	sampledAt float64
	samples   []voteSample
}

// step takes a reading of bpm, at seconds into the sound, heard as clearly as
// conf says.
func (v *tempoVote) step(at, bpm, conf float64) {
	if bpm <= 0 {
		return
	}
	v.samples = append(v.samples, voteSample{at: at, bpm: bpm, conf: conf})
	if len(v.samples) > voteCap {
		v.samples = v.samples[len(v.samples)-voteCap:]
	}
	if conf < voteSure {
		return
	}
	if v.shown == 0 {
		v.shown = bpm
		return
	}
	var same, fast, slow, other []voteSample
	for _, s := range v.samples {
		if s.conf < voteSure {
			continue
		}
		switch r := s.bpm / v.shown; {
		case nearRatio(r, 1):
			same = append(same, s)
		case nearRatio(r, 1.5), nearRatio(r, 2):
			fast = append(fast, s)
		case nearRatio(r, 0.5), nearRatio(r, 2.0/3), nearRatio(r, 0.75), nearRatio(r, 0.8):
			slow = append(slow, s)
		default:
			other = append(other, s)
		}
	}
	switch {
	case held(fast, fastNeed, fastFor, fastSure):
		v.shown = medianOf(fast)
	case held(other, otherNeed, otherFor, otherSure):
		v.shown = medianOf(other)
	case held(slow, slowNeed, slowFor, slowSure) && at-lastAt(same) > slowQuiet:
		v.shown = medianOf(slow)
	}
}

// nearRatio reports whether r is q, or near it: readings are rounded and
// interpolated, so nothing is exact.
func nearRatio(r, q float64) bool { return math.Abs(r-q) <= voteNear*q }

// held reports whether a class of readings fills the share the tempo shown
// waits for: enough of them, over enough seconds, and clear enough.
func held(class []voteSample, need int, span, sure float64) bool {
	if len(class) < need {
		return false
	}
	var confs []float64
	for _, s := range class {
		confs = append(confs, s.conf)
	}
	if medianFloats(confs) < sure {
		return false
	}
	return class[len(class)-1].at-class[0].at >= span
}

// lastAt is when a class of readings was last heard, or -inf where it never
// was.
func lastAt(class []voteSample) float64 {
	if len(class) == 0 {
		return math.Inf(-1)
	}
	return class[len(class)-1].at
}

// medianOf is the middle of a class of readings, which is the reading the
// class stands for.
func medianOf(class []voteSample) float64 {
	vals := make([]float64, len(class))
	for i, s := range class {
		vals[i] = s.bpm
	}
	return medianFloats(vals)
}

// medianFloats is the middle of the values.
func medianFloats(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sort.Float64s(vals)
	return vals[len(vals)/2]
}
