package player

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/audio"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
)

// A smart transition goes from one song to the next by how the one ends and
// the other begins, as measured of their sound, rather than over a length
// set for all of them: it leaves out the silence files end and begin with,
// and joins them in one of four ways, as automix.go chooses: cut on a beat,
// the low end handed over, riding a dying tail, or an even fade. A song's
// end is measured from a second decoder of its download, once that is
// whole; the next song's beginning as it preloads. Unmeasured, songs fade
// for plainFade.

const (
	// plainFade is how long songs fade into each other where one's end
	// could not be measured.
	plainFade = 3 * time.Second
	// Songs that join hard overlap for hardOverlap.
	hardOverlap = 200 * time.Millisecond
	// endWindow is how much of a song's end is measured, and startWindow of
	// the next one's start.
	endWindow   = 30 * time.Second
	startWindow = 20 * time.Second
	// smartLead is how long before its end a song is measured and the next
	// one loads: the window, with room to open and decode.
	smartLead = endWindow + 15*time.Second
	// stemLead is how much sooner it is measured where its stems are to be
	// parted: 20-25 s for each side, one after the other, on a quarter of
	// a recent CPU, after the next one has opened and been measured, with
	// room for a slower or busy one. 45 s was found short: the second side
	// was still being parted as the join began.
	stemLead = 90 * time.Second
	// glideLead is how much sooner again it is measured where the models
	// hear it: the longest slide to the next one's tempo and arming, with
	// room. Measured in Cloudy on a song of 3m17s, with the stems parted,
	// the plan came 109 s after measuring began, 16 s past where its slide
	// was to start, and the slide was lost.
	glideLead = mostGlide + armLead + 10*time.Second
	// smartLeast is how long a song must be to be measured.
	smartLeast = 2 * endWindow
	// envStep is how long each stretch of an envelope is.
	envStep = 50 * time.Millisecond
	// silentDB is under what a stretch is silence, as an RMS of full scale:
	// low enough to keep the end of a fade and a room's reverb.
	silentDB = -60.0
	// leastBody is how loud a song must be, for its end to be told from
	// silence.
	leastBody = -45.0
)

// An envelope is how loud a stretch of a song is, in dB of full scale,
// every envStep.
type envelope []float64

// body is how loud the stretch is where it is loud, not at its loudest.
func (e envelope) body() float64 {
	if len(e) == 0 {
		return math.Inf(-1)
	}
	s := slices.Sorted(slices.Values(e))
	return s[(len(s)-1)*85/100]
}

// after returns when the last step over db ends, or false with none.
func (e envelope) after(db float64) (time.Duration, bool) {
	for i := len(e) - 1; i >= 0; i-- {
		if e[i] > db {
			return time.Duration(i+1) * envStep, true
		}
	}
	return 0, false
}

// before returns when the first step over db starts, or false with none.
func (e envelope) before(db float64) (time.Duration, bool) {
	for i, v := range e {
		if v > db {
			return time.Duration(i) * envStep, true
		}
	}
	return 0, false
}

// readEnvelope reads dec on from where it is, for most at most, and returns
// its envelope and how many frames there were.
func readEnvelope(ctx context.Context, dec audio.Decoder, most time.Duration, m *edgeMeter) (envelope, int64, error) {
	ch, rate := max(1, dec.Channels()), dec.SampleRate()
	if rate <= 0 {
		return nil, 0, io.ErrUnexpectedEOF
	}
	step := max(1, int(envStep.Seconds()*float64(rate)))
	limit := int64(most.Seconds() * float64(rate))
	var env envelope
	var frames int64
	var sum float64
	n := 0
	add := func() {
		env = append(env, 10*math.Log10(sum/float64(n*ch)+1e-12))
		sum, n = 0, 0
	}
	buf := make([]float32, 4096*ch)
	for frames < limit {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		k, err := dec.Read(buf)
		if m != nil && k > 0 {
			m.write(buf[:k-k%ch], ch)
		}
		for i := 0; i+ch <= k; i += ch {
			for _, v := range buf[i : i+ch] {
				sum += float64(v) * float64(v)
			}
			frames++
			if n++; n == step {
				add()
			}
		}
		if err == io.EOF || err == nil && k == 0 {
			break
		}
		if err != nil {
			return nil, 0, err
		}
	}
	if n > 0 {
		add()
	}
	return env, frames, nil
}

// A songEnd is how a song ends: quiet is where it falls well under its body
// for good, end where its sound does, and length where its file does, all
// from its start.
type songEnd struct {
	quiet, end, length time.Duration
	// Of its last seconds of sound: how loud, in dB of full scale, whether
	// that is as loud as the song (it ends hot, cut off rather than dying
	// away), and how fast it falls, in dB a second.
	level float64
	hot   bool
	slope float64
	edge  edge
}

// measureEnd measures the end of the song s decodes.
func measureEnd(ctx context.Context, s audio.Decoder, find BeatFinder, part bool) (songEnd, heardWindow, bool) {
	rate, total := s.SampleRate(), s.Len()
	if rate <= 0 || total <= 0 {
		return songEnd{}, heardWindow{}, false
	}
	from := max(0, total-int64(endWindow.Seconds()*float64(rate)))
	if s.SetPosition(from) != nil {
		return songEnd{}, heardWindow{}, false
	}
	m := newEdgeMeter(rate, time.Duration(float64(from)/float64(rate)*float64(time.Second)))
	m.listen(find)
	m.part = part
	env, n, err := readEnvelope(ctx, s, 2*endWindow, m)
	if err != nil {
		return songEnd{}, heardWindow{}, false
	}
	at := func(frames int64) time.Duration {
		return time.Duration(float64(frames) / float64(rate) * float64(time.Second))
	}
	// A file that does not end where it says, as a variable bit rate MP3
	// that seeks to the wrong place: where in it the end is heard is not
	// known.
	if d := at(from+n) - at(total); d > 500*time.Millisecond || d < -500*time.Millisecond {
		return songEnd{}, heardWindow{}, false
	}
	e, ok := endOf(env, at(from), at(from+n))
	if !ok {
		return e, heardWindow{}, false
	}
	e.edge = m.heard(ctx, find)
	return e, heardWindow{pcm: m.pcm, from: from, rate: rate}, true
}

// A heardWindow is the sound of a stretch of a song, two channels from frame
// from at rate, kept for its stems to be parted.
type heardWindow struct {
	pcm  []float32
	from int64
	rate int
}

// stemSpan is how much of a song's start is parted into stems: as much as
// of its end, for the join to come in over after its silence.
const stemSpan = endWindow

// endOf is the songEnd of a song whose envelope from start on is env, its
// file ending at length.
func endOf(env envelope, start, length time.Duration) (songEnd, bool) {
	body := env.body()
	end, ok := env.after(silentDB)
	if !ok || body < leastBody {
		return songEnd{}, false
	}
	quiet, _ := env.after(body - 20)
	sound := min(start+end, length)
	e := songEnd{quiet: min(start+quiet, sound), end: sound, length: length}
	// The last seconds before it falls well under its body.
	q := int(quiet / envStep)
	e.level = env.mean(q-int(edgeSpan/envStep), q)
	e.hot = e.level >= body-hotDB
	e.slope = env.slope(int(end/envStep)-int(slopeSpan/envStep), int(end/envStep))
	return e, true
}

// A songStart is how a song begins: after lead of silence, its sound takes
// rise to come up to its body.
type songStart struct {
	lead, rise time.Duration
	// Of its first seconds of sound: how loud, and whether at once as loud
	// as the song.
	level float64
	hot   bool
	edge  edge
}

// startOf is the songStart of a song whose envelope from its start is env.
func startOf(env envelope) (songStart, bool) {
	body := env.body()
	lead, ok := env.before(silentDB)
	if !ok || body < leastBody {
		return songStart{}, false
	}
	up, _ := env.before(body - 10)
	s := songStart{lead: lead, rise: max(0, up-lead)}
	l := int(lead / envStep)
	s.level = env.mean(l, l+int(edgeSpan/envStep))
	s.hot = s.rise <= hotRise && env.mean(l, l+int(time.Second/envStep)) >= body-hotDB
	return s, true
}

// How long the edges' level is measured over, how long the end's fall,
// how near the song's body an edge is hot, and how soon a hot start rises.
const (
	edgeSpan  = 4 * time.Second
	slopeSpan = 8 * time.Second
	hotDB     = 4.0
	hotRise   = 150 * time.Millisecond
)

// mean is the level of steps from to to, as a mean of power, in dB; -inf
// with none.
func (e envelope) mean(from, to int) float64 {
	from, to = max(from, 0), min(to, len(e))
	if to <= from {
		return math.Inf(-1)
	}
	var p float64
	for _, v := range e[from:to] {
		p += math.Pow(10, v/10)
	}
	return 10 * math.Log10(p/float64(to-from)+1e-12)
}

// slope is how fast the level of steps from to to rises, in dB a second, as
// the least-squares line through them: falling, it is negative.
func (e envelope) slope(from, to int) float64 {
	from, to = max(from, 0), min(to, len(e))
	n := float64(to - from)
	if n < 2 {
		return 0
	}
	var sx, sy, sxx, sxy float64
	for i, v := range e[from:to] {
		x := float64(i) * envStep.Seconds()
		v = max(v, silentDB)
		sx, sy, sxx, sxy = sx+x, sy+v, sxx+x*x, sxy+x*v
	}
	d := n*sxx - sx*sx
	if d == 0 {
		return 0
	}
	return (n*sxy - sx*sy) / d
}

// An ending is the end of the song playing, being measured: v and ok are
// known once done closes.
type ending struct {
	done  chan struct{}
	stop  context.CancelFunc
	v     songEnd
	ok    bool
	stems *stemJob // its parting into stems, once done closes; nil for none
}

func (e *ending) ready() bool {
	select {
	case <-e.done:
		return true
	default:
		return false
	}
}

// measureEnding starts measuring the end of the song playing, once all of
// it is in, unless it was.
func (p *Player) measureEnding() {
	s, _ := p.stream.(*checkedStream)
	if p.ending != nil || s == nil || !s.whole() {
		return
	}
	dl, _ := s.source()
	ctx, cancel := context.WithCancel(context.Background())
	// Its stems come after it is measured, and may take longer.
	partCtx, stopParting := context.WithCancel(context.Background())
	e := &ending{done: make(chan struct{}), stop: func() { cancel(); stopParting() }}
	p.ending = e
	durationMs := p.track.Duration
	find, part := p.Beats, p.Stems
	key := fmt.Sprintf("%d-end", p.track.ID)
	// Parted once the next one's start is heard.
	var after <-chan struct{}
	if n := p.pre; n != nil {
		after = n.started
	}
	go func() {
		defer close(e.done)
		defer cancel()
		ms, err := openSharedContext(ctx, dl, durationMs)
		if err != nil {
			return
		}
		defer ms.Close()
		var w heardWindow
		e.v, w, e.ok = measureEnd(ctx, ms, find, part != nil)
		if e.ok && part != nil && len(w.pcm) > 0 {
			e.stems = partWindow(partCtx, part, key, w.pcm, w.from, w.rate, after)
		}
	}()
}

// measureStart measures how the preload's song begins, once it opened.
func (n *preload) measureStart(find BeatFinder, part StemFinder) {
	defer close(n.started)
	select {
	case <-n.audio:
	case <-n.starting.Done():
		return
	}
	if n.err != nil || n.s == nil {
		return
	}
	dl, _ := n.s.source()
	if dl == nil {
		return
	}
	ms, err := openSharedContext(n.starting, dl, n.track.Duration)
	if err != nil {
		return
	}
	defer ms.Close()
	m := newEdgeMeter(ms.SampleRate(), 0)
	m.listen(find)
	m.part = part != nil
	most := startWindow
	if m.part {
		most = max(most, stemSpan)
	}
	if env, _, err := readEnvelope(n.starting, ms, most, m); err == nil {
		// How it starts is of its first startWindow, whatever more was
		// read for its stems.
		n.start, n.startOK = startOf(env[:min(len(env), int(startWindow/envStep))])
		if n.startOK {
			n.start.edge = m.heard(n.starting, find)
			if m.part && len(m.pcm) > 0 {
				n.stems = partWindow(n.starting, part, fmt.Sprintf("%d-start", n.track.ID), m.pcm, 0, ms.SampleRate(), nil)
			}
		}
	}
}

// partedStart is the stems of the preload's start, once parted.
func (n *preload) partedStart() *stemWindow {
	select {
	case <-n.started:
		return n.stems.ready()
	default:
		return nil
	}
}

// begins returns how the preload's song begins, if it is measured yet.
func (n *preload) begins() (songStart, bool) {
	select {
	case <-n.started:
		return n.start, n.startOK
	default:
		return songStart{}, false
	}
}

// A transition is how one song goes into the next: from at on, the one
// fades out over out, and the next, from skip into it, in over in; shaped
// as shape says.
type transition struct {
	at, out, in, skip time.Duration
	shape
}

// planTransition plans how a song that ends as e says goes into one that
// begins as s says, if known, the song playing being at now. Nothing else
// starts before sung, the end of the words, unless the words go on to the
// end. Songs that follow each other on their album are not mixed: only a
// silence between them goes. False with nothing to do but play on to the
// end.
func planTransition(e songEnd, s songStart, known bool, sung time.Duration, album bool, now time.Duration) (transition, bool) {
	if album {
		if e.length-e.end < time.Second {
			return transition{}, false
		}
		return transition{at: e.end, out: hardOverlap, in: hardOverlap, shape: shape{stretch: 1, why: "next on its album"}}, true
	}
	c := chooseStyle(e, s, known)
	m := shape{style: c.style, key: c.key, tempo: c.tempo.rel, stretch: 1, echo: c.echo, why: c.why}
	end := e.end
	left := max(0, end-now)
	bpm := e.edge.tempo()
	var beat time.Duration
	if bpm > 0 {
		beat = time.Duration(60 / bpm * float64(time.Second))
	}
	m.beat = beat
	out, outOK := e.edge.gridNear(end)

	if c.style == beatCut {
		// On the last beat that leaves the cut's fade before the sound ends,
		// within the last cutLead; the next starts at its sound, on it.
		room := min(cutLead, end/4, left)
		cut := end - cutFade
		onBar := false
		if bars, ok := e.edge.barGridNear(cut); ok {
			// On a bar line, where the model heard them, within the last
			// bar if that is longer than cutLead: the next song's first bar
			// lands on it, not on a beat in the middle of one.
			n := math.Floor(float64(cut-bars.offset) / float64(bars.period))
			reach := min(max(room, bars.period), end/4, left)
			if b := bars.offset + time.Duration(n*float64(bars.period)); b >= end-reach && b > now+cutFade {
				cut, onBar = b, true
			}
		}
		if !onBar && outOK {
			n := math.Floor(float64(cut-out.offset) / float64(out.period))
			if b := out.offset + time.Duration(n*float64(out.period)); b >= end-room && b > now+cutFade {
				cut = b
			}
		}
		if cut-cutFade < now {
			return plainEnd(e, m, s, known, now), true
		}
		t := transition{at: cut - cutFade, out: cutFade, in: cutFade, shape: m}
		if known {
			t.skip = min(maxTail, s.lead)
		}
		return t, true
	}

	// How long the join can be sure of only one voice: the song's tail
	// after its words, where they leave room for a join at all.
	voice := time.Duration(math.MaxInt64)
	if sung > 0 && end-sung >= leastMix {
		voice = end - sung
	}
	want := defaultOverlap
	if beat > 0 {
		want = phraseBeats * beat
	}
	want = time.Duration(float64(want) * c.scale)
	ceiling := min(mostMix, end/4, voice, left)
	d := quantise(min(want, ceiling), beat, ceiling)
	if d < leastMix {
		return plainEnd(e, m, s, known, now), true
	}
	if known {
		m.tilt = c.tilt
	}
	m.stretch = c.tempo.stretch
	m.together = together[c.style]
	m.bands = c.style != plainBlend
	m.sweep = c.style == bassSwap

	// Flush against the last sound; from the top of its dying away where
	// that starts sooner; never before the words end.
	latest := end - d
	body := max(e.quiet, end-maxTail)
	anchor := min(latest, max(body, sung, now))
	at := anchor
	onBar := false
	if bars, ok := e.edge.barGridNear(anchor); ok {
		// On the first bar line from there, where the model heard them
		// and it leaves the join its room; else on the one before, the
		// song ending gone less than a bar before its sound is.
		if b := anchor + bars.phase(anchor); b <= latest {
			at, onBar = b, true
		} else if b -= bars.period; b > now && b >= sung {
			at, onBar = b, true
		}
	}
	if !onBar && outOK {
		// On a beat, within one.
		if b := out.snap(anchor, beat); b >= min(anchor, latest) && b <= latest {
			at = b
		}
	}
	// The song ending bent plays the join's beats faster or slower: as
	// heard, the join is as much shorter or longer, and still ends with
	// its sound.
	heard := time.Duration(float64(d) / m.stretch)
	t := transition{at: at, out: heard, in: heard, shape: m}
	if m.stretch != 1 {
		// It slides to the tempo it is bent to over the bars before, not
		// with a jump as the join starts: as long as there is still time to
		// set it up for.
		t.glide = min(glideFor(m.stretch), max(0, at-now-armLead))
		t.shape.why += fmt.Sprintf("; slid to %.1f%% over %.1f s before", m.stretch*100, t.glide.Seconds())
	}
	if known {
		// Past the next song's silence, then on to the beat of it that lands
		// on the next beat of the song ending, as fast as that plays.
		floor := min(maxTail, max(0, s.lead-entryMargin))
		inBars, inOK := s.edge.barGridNear(floor)
		outBars, outBarsOK := e.edge.barGridNear(at)
		if inOK && outBarsOK {
			// Bar on bar: its bar line comes in on the next one of the
			// song ending.
			phase := time.Duration(float64(outBars.phase(at)) / m.stretch)
			t.skip = alignEntry(floor, inBars, true, phase, true)
			t.shape.why += "; bar lines matched"
		} else {
			in, inOK := s.edge.gridNear(floor)
			var phase time.Duration
			if outOK {
				out, _ = e.edge.gridNear(at)
				phase = time.Duration(float64(out.phase(at)) / m.stretch)
			}
			t.skip = alignEntry(floor, in, inOK, phase, outOK)
		}
	}
	return t, true
}

// How fast a song ending slides to the tempo it is bent to, as a share of
// its speed a second, and for how long at most: 8% in 16 s, under what is
// heard as a song speeding up rather than a song played.
const (
	glideRate = 0.005
	mostGlide = 16 * time.Second
)

// glideFor is how long a song ending slides to speed over, in its own time.
func glideFor(speed float64) time.Duration {
	return min(mostGlide, time.Duration(math.Abs(speed-1)/glideRate*float64(time.Second)))
}

// slid is how long a glide of the song ending is heard to last, as it
// speeds up or slows down evenly to its speed through it.
func (m shape) slid() time.Duration {
	if m.glide <= 0 || !(m.stretch > 0) || m.stretch == 1 {
		return 0
	}
	return time.Duration(2 * float64(m.glide) / (1 + m.stretch))
}

// heardAt is when, as the song ending is heard, the join starts: at of it,
// sooner or later by as much as its glide sped it up or slowed it down.
func (t transition) heardAt() time.Duration { return t.at - t.glide + t.slid() }

// plainEnd is the join of a song that leaves no room for the one chosen:
// an even fade up to the end of its sound, as long as there is room for,
// or none, on from the end of it; without the silence after, or the next
// one's before. A cut with an echo stays thrown.
func plainEnd(e songEnd, m shape, s songStart, known bool, now time.Duration) transition {
	echo := m.echo && m.style == beatCut
	m.style, m.together, m.bands, m.sweep, m.tilt, m.stretch = plainBlend, 0, false, false, [2]float64{}, 1
	m.echo = echo
	d := min(plainFade, e.end/4, max(0, e.end-now))
	t := transition{at: e.end - d, out: d, in: d, shape: m}
	if d < leastMix {
		m.echo = false
		m.why += "; no room to join, so on at the end of its sound"
		t = transition{at: max(0, e.end-hardOverlap), out: hardOverlap, in: hardOverlap, shape: m}
	} else {
		t.shape.why += "; no room to join as chosen, so an even fade"
	}
	if known {
		t.skip = min(maxTail, max(0, s.lead-entryMargin))
	}
	return t
}

// sungUntil is when the last of the words of lines is sung, or 0 for none:
// where only the start of the line is known, a few seconds after.
func sungUntil(lines []lyrics.Line) time.Duration {
	if len(lines) == 0 || lyrics.IsPlain(lines) {
		return 0
	}
	for _, l := range slices.Backward(lines) {
		if l.Text == "" {
			continue
		}
		if l.Timed && len(l.Words) > 0 {
			return l.Words[len(l.Words)-1].End
		}
		return l.At + min(max(0, l.End-l.At), 4*time.Second)
	}
	return 0
}

// nextOnAlbum reports whether next follows t on the album both are on.
func nextOnAlbum(t, next *netease.Track) bool {
	return t.Album.ID != 0 && t.Album.ID == next.Album.ID && t.No > 0 && next.No == t.No+1 && t.Cd == next.Cd
}

// smart reports whether songs go into each other by how they end and begin.
func (p *Player) smart() bool { return p.Smart != nil && p.Smart() }

// smartEnd goes into the track at order[at], or round again, as its
// transition says, when it is time. False when the end is not measured, and
// the plain fade is to be made.
func (p *Player) smartEnd(at int) bool {
	p.measureEnding()
	e := p.ending
	if e == nil || !e.ready() || !e.ok {
		return false
	}
	if p.endFade == p.gen {
		return true
	}
	if p.repeat == RepeatOne {
		// Round again, without the silence.
		if e.v.length-e.v.end >= time.Second && time.Since(p.roundAt) > time.Second && p.due(e.v.end) {
			p.roundAt = time.Now()
			p.ended()
		}
		return true
	}
	n := p.pre
	if p.isArmed() && p.armed.plan != nil && p.armed.pre != n {
		// Armed for a song no longer next: its end plays on, for the one
		// next now to be planned afresh.
		p.disarm()
	}
	if n == nil {
		return true
	}
	next := p.queue[p.order[at]]
	start, known := n.begins()
	var sung time.Duration
	if p.lyricsLoaded {
		sung = sungUntil(p.lyrics)
	}
	t, ok := planTransition(e.v, start, known, sung, nextOnAlbum(p.track, &next), p.Position())
	// Not in yet, the next starts as soon as it is, over what is left of
	// the end. Set up before the song ending starts to slide to the next
	// one's tempo, if it does.
	armed := p.isArmed()
	if !armed && (!ok || !p.due(t.at-t.glide-armLead)) {
		return true
	}
	// Its end set to fade out well before the frames are decoded; the
	// next comes in under it a moment before, lined up on the frame.
	if !armed {
		in := p.stemsFor(&t, n)
		p.arm(t.heardAt(), t.out, &t.shape)
		if p.armed != nil {
			plan := t
			p.armed.in, p.armed.plan, p.armed.pre, p.armed.known = in, &plan, n, known
			p.lastJoin = t.why
		} else if p.layer != nil {
			p.layer.use(nil)
		}
	}
	// When the join starts as the song ending is heard, slid or not: as
	// armed, which a plan made again since, the song heard sooner or later
	// than played, does not move.
	if p.armed == nil || !p.due(p.armed.at-crossLead) || !n.ready() || n.err != nil {
		return true
	}
	if pl := p.armed.plan; pl != nil && (p.armed.known || !known || !ok) {
		// As armed: the song ending already fades as that plan has it, and
		// the next one's stems are laid out for where it starts. Only
		// where the next starts, heard since, is taken from a plan anew.
		t = *pl
	}
	if n.info != nil && n.info.Path != "" {
		if _, mp3 := n.s.(*mp3Stream); mp3 {
			// The listener's own MP3 may be of a variable bit rate, in
			// which a seek lands too far.
			t.skip = 0
		}
	}
	t.out = p.armed.d
	t.in = min(t.in, t.out)
	if j := p.armed.join; j != nil && j.stems {
		t.in = t.out // the stems lay both sides over the same join
	}
	p.endFade = p.gen
	p.startAt = t.skip
	p.crossTo(at, t.out, t.in)
	return true
}

// LastJoin is how the last smart join was planned, in words: what was
// heard, the style chosen and what shaped it.
func (p *Player) LastJoin() string { return p.lastJoin }

// due reports whether the track playing is at pos, or past it. A moment
// before, the player looks again just then, finer than watchEnd does.
func (p *Player) due(pos time.Duration) bool {
	wait := pos - p.Position()
	if wait <= 5*time.Millisecond {
		return true
	}
	if wait < 300*time.Millisecond && p.endWait != p.gen {
		p.endWait = p.gen
		gen := p.gen
		time.AfterFunc(wait, func() {
			p.post(func() {
				if gen != p.gen {
					return
				}
				p.endWait = 0
				if p.out != nil {
					p.nearEnd(p.out.Duration() - p.out.Position())
				}
			})
		})
	}
	return false
}
