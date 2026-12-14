package app

import (
	"math"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/scene"
)

// 换景 (#515) sets each part of a song on a stage set of its own, as a
// lyric video does: a song is cut into sections (internal/scene), each
// takes one of its group's three sets by how loud it is, and a line is
// cut at its words into two or three shots, each with a composition of
// its own, that push in along the section's flow as they are sung. The
// group, of four, suits the song: 安静, 复古纸感, 几何科技 or 流行高能.
//
// Everything on it is a function of where the song is, as the preview
// of #515 drew it: the same position draws the same frame.

// The sets, as the groups name them, and the groups' sets for their quiet,
// middling and loud sections.
const (
	setDebris   = iota // 碎屑场
	setStrands         // 线场
	setFull            // 满屏
	setWindow          // 窗景
	setProgress        // 进度
	setRain            // 雨窗
	setSky             // 天空大字
	setNote            // 横线纸
	setClip            // 剪报拼贴
	setGrid            // 透视网格
	setSplit           // 双色劈屏
	setPop             // 波普放射线
	sceneSets
)

var sceneGroups = [4][3]int{
	{setWindow, setRain, setSky},
	{setNote, setStrands, setClip},
	{setGrid, setDebris, setProgress},
	{setSplit, setPop, setFull},
}

// black is the darkest the sets go.
var black = ui.RGB(0, 0, 0)

// sceneGroupNames names the groups, as the menu shows them.
var sceneGroupNames = [4]string{"安静", "复古纸感", "几何科技", "流行高能"}

// sceneOpen is which groups songs are set in and the menu offers; the
// rest are still being worked on.
var sceneOpen = [4]bool{1: true}

// sceneOffered is group g if it is open, else the first that is.
func sceneOffered(g int) int {
	if sceneOpen[g] {
		return g
	}
	for i, ok := range sceneOpen {
		if ok {
			return i
		}
	}
	return g
}

// The ways one section's set gives way to the next one's, and how long
// each takes.
const (
	trPull   = iota // the old set shrinks to a card and flies off
	trBlinds        // nine bands open from their middles
	trWipe          // a slanted band wipes across
	trGlitch        // strips of the new set jump in, jittering
)

var trLength = [4]float64{trPull: 0.9, trBlinds: 0.7, trWipe: 0.8, trGlitch: 0.7}

// sceneTransitions are each group's transitions, in turn.
var sceneTransitions = [4][4]int{
	{trPull, trBlinds, trPull, trBlinds},
	{trWipe, trPull, trWipe, trBlinds},
	{trGlitch, trBlinds, trGlitch, trPull},
	{trWipe, trGlitch, trWipe, trGlitch},
}

// sceneEntries are how the words of a shot come in, by set, in turn from
// shot to shot.
var sceneEntries = [sceneSets][3]sceneEntry{
	setDebris:   {enType, enBoxed, enScramble},
	setStrands:  {enInk, enSplit, enScatter},
	setFull:     {enSlam, enMask, enScatter},
	setWindow:   {enEcho, enArc, enEcho},
	setProgress: {enType, enFlip, enSlam},
	setRain:     {enInk, enType, enEcho},
	setSky:      {enSlam, enArc, enScatter},
	setNote:     {enType, enInk, enBoxed},
	setClip:     {enSlam, enSplit, enScatter},
	setGrid:     {enScramble, enFlip, enType},
	setSplit:    {enMask, enType, enSplit},
	setPop:      {enSlam, enEcho, enBoxed},
}

type sceneEntry int

const (
	enSlam sceneEntry = iota
	enType
	enScramble
	enBoxed
	enMask
	enSplit
	enScatter
	enInk
	enEcho
	enArc
	enFlip
)

// sceneModes are how each set lays a shot's words out, in turn.
var sceneModes = [sceneSets][3]layMode{
	{modeRow, modeStack, modeTilt}, {modeColumn, modeTilt, modeColumn}, {modeRow, modeTilt, modeStack},
	{modeRow, modeColumn, modeRow}, {modeRow, modeTilt, modeRow}, {modeRow, modeColumn, modeRow},
	{modeRow, modeStack, modeTilt}, {modeRow, modeRow, modeStack}, {modeTilt, modeRow, modeStack},
	{modeRow, modeStack, modeRow}, {modeRow, modeTilt, modeStack}, {modeTilt, modeRow, modeStack},
}

type layMode int

const (
	modeRow layMode = iota
	modeStack
	modeTilt
	modeColumn
)

// sceneDark are the dark sets, where a line's main word lands in red and
// cyan coming together.
func sceneDark(set int) bool {
	return set == setDebris || set == setWindow || set == setProgress || set == setGrid
}

// A sceneShot is a part of a line, cut at its words, or a section's
// opening shot of no words.
type sceneShot struct {
	bridge    bool
	sec       int
	line      int     // the line it is of, -1 for a bridge
	at, next  float64 // when it comes in, and the next one does
	t0        float64 // when its composition starts to build
	hd        float64 // how long it takes to give way to the next
	words     []sceneWord
	hero      int  // its main word: the one held longest
	main      bool // it holds its line's main word
	first     bool // it opens its line
	lidx, idx int  // its line's place in the section, and its own
	seed      float64
	flow      float64 // the way it moves, in radians
	// lean is the way it leans, 1 or -1: a tilted line and the panels
	// about it lean one way, the next shot's the other.
	lean       float64
	hasNext    bool
	wm         string // the watermark: another line's main word
	lays       [sceneSets]*sceneLayout
	cjk        bool
	textLength int
}

type sceneWord struct {
	text       string // without the spaces after it
	start, end float64
	space      bool // spaces follow it
	part       bool // a particle, set smaller
}

type sceneSection struct {
	start, end float64
	role       scene.Role
	chorus     bool
	shots      []*sceneShot
	first      *sceneShot // its first shot of words
}

// A scenePlan is a song as 換景 sets it: its sections and their shots.
type scenePlan struct {
	head     *lyrics.Line
	n        int
	id       int64
	dur      float64
	measured bool // the roles come from the loudness curve
	secs     []sceneSection
	w, h     float64 // the stage the layouts are for
	family   string
	amp      float64 // the animation intensity the layouts are for
	texts    map[string]*sceneText
	flashes  map[string]*sceneText // passing text, a few kept
	sets     sceneSetCache
}

// sceneState is what 换景 keeps between frames.
type sceneState struct {
	dim  float32 // how far a hot comment has come over the words
	plan *scenePlan
	// The cover, procedural window and sprites, made once.
	sprites sceneSprites
	pick    scenePick
}

// sceneOn reports whether 换景 takes the stage, which it does with
// lyrics timed by the line at least, and while they load.
func (a *app) sceneOn(lines []lyrics.Line) bool {
	return a.npPane == paneStage && a.settings.StageStyle == "scene" && !lyrics.IsPlain(lines)
}

// sceneStage draws 换景 over the whole of Now Playing, under its tabs and
// bar.
// art is the song's own cover, nil while it loads, which the group is
// chosen by; shown is the cover showing, perhaps still the last song's.
func (a *app) sceneStage(c *ui.Context, tr *netease.Track, art, shown *artwork, accent ui.Color) {
	lines, _ := a.shownLyrics()
	dur := a.pl.Duration()
	ui.Box(c.Key("scene")).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().
		Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W < 2 || r.H < 2 {
				return
			}
			// The stage is painted again, not the view built again: as a
			// video is, at 60 frames a second or as near as the display
			// shows evenly.
			if a.pl.Playing() {
				switch a.motion {
				case motionFull:
					p.AnimationFrameRate(60)
				case motionLite:
					p.After(33 * time.Millisecond)
				default:
					p.After(66 * time.Millisecond)
				}
			}
			t := a.lyricNow(p.Now(), a.pl).Seconds()
			plan := a.scenePlanFor(tr, lines, dur, t)
			plan.size(float64(r.W), float64(r.H), a.lyricFamily(), a.stageAmp())
			group, from := a.sceneGroup(tr, lines, art, plan, t)
			lyricA := 1 - (1-quietFaded)*float64(a.scene.dim)
			if a.scene.dim > 0.98 {
				lyricA = 0
			}
			g := &sceneG{
				p: p, W: float64(r.W), H: float64(r.H), a: 1,
				t:     t,
				still: a.motion != motionFull, off: a.motion == motionOff,
				plan: plan, group: group, from: from, lyricA: lyricA, pal: scenePalette(accent),
				art: shown, sp: &a.scene.sprites, beat: 1,
			}
			// The clip outside the move: a clip moved is drawn through a
			// mask, which everything in it would be.
			p.Clip(r, 0, func() {
				if r.X == 0 && r.Y == 0 {
					// Unmoved, the transitions' slats and strips are cut
					// straight too.
					g.frame()
					return
				}
				p.Transform(ui.Translation(r.X, r.Y), 0, 0, g.frame)
			})
		})
}

// scenePlanFor returns the plan of the song playing, with lines, made
// again when they change. The sections up to t keep their roles when the
// loudness comes: only those to come change.
func (a *app) scenePlanFor(tr *netease.Track, lines []lyrics.Line, dur time.Duration, t float64) *scenePlan {
	var head *lyrics.Line
	if len(lines) > 0 {
		head = &lines[0]
	}
	var id int64
	if tr != nil {
		id = tr.ID
	}
	curve, measured := a.pl.LoudnessCurve()
	p := a.scene.plan
	if p != nil && p.head == head && p.n == len(lines) && p.id == id && p.dur == dur.Seconds() && p.measured == measured {
		return p
	}
	if p != nil && p.head == head && p.n == len(lines) && p.id == id && p.dur == dur.Seconds() {
		// Only the loudness came: the shots stay, the roles to come change.
		var kept []scene.Role
		for i := range p.secs {
			if p.secs[i].start <= t {
				kept = append(kept, p.secs[i].role)
			}
		}
		p.roles(curve, measured)
		for i, r := range kept {
			p.secs[i].role = r
		}
		return p
	}
	p = planScene(lines, dur)
	p.head, p.n, p.id = head, len(lines), id
	p.roles(curve, measured)
	a.scene.plan = p
	return p
}

// roles sets each section's role, by the loudness curve if it is known.
func (p *scenePlan) roles(curve []float32, measured bool) {
	secs := make([]scene.Section, len(p.secs))
	for i, s := range p.secs {
		secs[i] = scene.Section{Start: secs2dur(s.start), End: secs2dur(s.end), Chorus: s.chorus, Level: math.NaN()}
	}
	if measured {
		scene.Levels(secs, curve)
	}
	for i, r := range scene.Roles(secs) {
		p.secs[i].role = r
	}
	p.measured = measured
}

func secs2dur(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// planScene cuts a song of lines, dur long, into its sections and shots.
func planScene(lines []lyrics.Line, dur time.Duration) *scenePlan {
	p := &scenePlan{dur: dur.Seconds()}
	cut := scene.Sections(lines, dur)
	if len(cut) == 0 {
		cut = []scene.Section{{Start: 0, End: max(dur, time.Minute)}}
	}
	for _, s := range cut {
		p.secs = append(p.secs, sceneSection{start: s.Start.Seconds(), end: s.End.Seconds(), chorus: s.Chorus})
	}
	// A section shows from a little before its first line, after the one
	// before it ends, for its opening shot and the change of set.
	for si := 1; si < len(p.secs); si++ {
		at := p.secs[si].start
		prev := 0.0
		for _, l := range lines {
			if l.At.Seconds() < at {
				prev = max(prev, lineEnd(&l))
			}
		}
		start := min(at-0.4, max(prev+0.3, at-6))
		p.secs[si].start = max(start, p.secs[si-1].start+1)
		p.secs[si-1].end = p.secs[si].start
	}
	for si := range p.secs {
		s := &p.secs[si]
		s.shots = append(s.shots, &sceneShot{bridge: true, sec: si, line: -1, at: s.start, seed: float64(900 + si*17)})
	}
	lidx := make([]int, len(p.secs))
	for li := range lines {
		l := &lines[li]
		words := sceneWords(l)
		if len(words) == 0 {
			continue
		}
		si := 0
		for k := range p.secs {
			if p.secs[k].start <= l.At.Seconds() {
				si = k
			}
		}
		hero := heroOf(words)
		cuts := shotCuts(words)
		from := 0
		for ci, to := range cuts {
			ws := words[from:to]
			sh := &sceneShot{sec: si, line: li, words: ws, first: ci == 0, lidx: lidx[si], seed: float64(li*31 + ci*7 + 3)}
			sh.at = l.At.Seconds()
			if ci > 0 {
				sh.at = ws[0].start - 0.12
			}
			if hero >= from && hero < to {
				sh.hero, sh.main = hero-from, true
			} else {
				sh.hero = heroOf(ws)
			}
			for _, w := range ws {
				for _, r := range w.text {
					sh.cjk = sh.cjk || unicode.Is(unicode.Han, r)
				}
				sh.textLength += utf8.RuneCountInString(w.text)
			}
			p.secs[si].shots = append(p.secs[si].shots, sh)
			from = to
		}
		lidx[si]++
	}
	for si := range p.secs {
		p.secs[si].finish()
	}
	return p
}

// lineEnd is when line l is sung to its end.
func lineEnd(l *lyrics.Line) float64 {
	end := max(l.End, l.At)
	if n := len(l.Words); n > 0 {
		end = max(end, l.Words[n-1].End, l.Words[n-1].Start+300*time.Millisecond)
	}
	return end.Seconds()
}

// finish orders a section's shots and sets when each gives way to the
// next, the way it moves, and its watermark.
func (s *sceneSection) finish() {
	shots := s.shots
	// A shot can't come in before the one before it: lines sung over
	// each other take turns.
	for i := 1; i < len(shots); i++ {
		shots[i].at = max(shots[i].at, shots[i-1].at+0.05)
	}
	idx, flow := 0, math.NaN()
	for i, sh := range shots {
		sh.next = s.end
		if i+1 < len(shots) {
			sh.next, sh.hasNext = shots[i+1].at, true
		}
		sh.t0 = sh.at
		if sh.bridge {
			sh.t0 = sh.at - 1.2
		} else {
			sh.idx = idx
			idx++
			if s.first == nil {
				s.first = sh
			}
		}
		// The flow is mostly up or down, each shot leaning a little: a
		// section reads as one long take.
		if math.IsNaN(flow) {
			flow = math.Pi/2*sign(rnd(sh.seed, 6)-0.5) + (rnd(sh.seed, 8)-0.5)*0.4
		} else {
			flow += (math.Pi/2*sign(math.Sin(flow)) - flow) * 0.3
			flow += (rnd(sh.seed, 7) - 0.5) * 0.5
		}
		sh.flow = flow
		sh.lean = sign(rnd(float64(sh.sec)*7+3, 43)-0.5) * float64(1-2*(sh.idx%2))
	}
	for i, sh := range shots {
		sh.hd = clamp((sh.next-sh.at)*0.3, 0.4, 1.1)
		if i+1 < len(shots) {
			nx := shots[i+1]
			// A last shot that ends with the song can take no time.
			sh.hd = max(min(sh.hd, (nx.next-nx.at)*0.9), 0.05)
		}
		var pool []*sceneShot
		for _, o := range shots {
			if !o.bridge && o.line != sh.line && o.main {
				pool = append(pool, o)
			}
		}
		if len(pool) > 0 {
			o := pool[int(rnd(sh.seed, 19)*float64(len(pool)))%len(pool)]
			sh.wm = o.words[o.hero].text
		}
	}
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

// sceneWords are the words of line l, in seconds, without the empty ones.
func sceneWords(l *lyrics.Line) []sceneWord {
	ws := l.Words
	if len(ws) == 0 {
		ws = lyrics.SpreadWords(l.Text, l.At, max(l.End, l.At+2*time.Second))
	}
	var out []sceneWord
	for i, w := range ws {
		text := trimRight(w.Text)
		if text == "" {
			if n := len(out); n > 0 {
				out[n-1].space = true
			}
			continue
		}
		end := lyrics.SungEnd(ws, i)
		// Marks ("'", ",") go with the word they follow.
		if n := len(out); n > 0 && !out[n-1].space && !hasLetter(text) {
			out[n-1].text += text
			out[n-1].end = max(out[n-1].end, end.Seconds())
			out[n-1].space = len(text) < len(w.Text)
			out[n-1].part = false
			continue
		}
		out = append(out, sceneWord{
			text: text, start: w.Start.Seconds(), end: max(end, w.Start+100*time.Millisecond).Seconds(),
			space: len(text) < len(w.Text), part: sceneParticles[text],
		})
	}
	return out
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return true
		}
	}
	return false
}

func trimRight(s string) string {
	for len(s) > 0 {
		r, n := utf8.DecodeLastRuneInString(s)
		if !unicode.IsSpace(r) {
			break
		}
		s = s[:len(s)-n]
	}
	return s
}

// sceneParticles are the little words set smaller than the rest.
var sceneParticles = map[string]bool{"的": true, "了": true, "把": true, "在": true, "我": true, "你": true, "着": true, "是": true, "一": true, "不": true, "们": true}

// heroOf is the word held longest.
func heroOf(ws []sceneWord) int {
	h, best := 0, -1.0
	for i, w := range ws {
		if d := w.end - w.start; d > best {
			h, best = i, d
		}
	}
	return h
}

// shotCuts cuts words into shots of about the same length, a short line
// into one, a long one into three, and returns where each ends. A shot
// doesn't start on a particle.
func shotCuts(ws []sceneWord) []int {
	total := 0
	for _, w := range ws {
		total += max(1, utf8.RuneCountInString(w.text)/2+boolInt(isWide(w.text)))
	}
	parts := 1
	switch {
	case total > 16 && len(ws) >= 3:
		parts = 3
	case total > 7 && len(ws) >= 2:
		parts = 2
	}
	var cuts []int
	acc, k := 0, 1
	for i, w := range ws {
		acc += max(1, utf8.RuneCountInString(w.text)/2+boolInt(isWide(w.text)))
		if k < parts && acc*parts >= total*k && i+1 < len(ws) {
			at := i + 1
			if ws[at].part && at+1 < len(ws) {
				continue
			}
			cuts = append(cuts, at)
			k++
		}
	}
	return append(cuts, len(ws))
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// isWide reports whether s is of Chinese, Japanese or Korean, whose
// characters each count as a word.
func isWide(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// frame draws the stage as it is at g.t.
func (g *sceneG) frame() {
	secs := g.plan.secs
	si := 0
	for i := range secs {
		if secs[i].start <= g.t {
			si = i
		}
	}
	if si > 0 && !g.off && g.setOf(si) != g.prevSet(si-1) {
		tr := sceneTransitions[g.group][(si-1)%4]
		if p := (g.t - secs[si].start) / trLength[tr]; p < 1 {
			g.transition(tr, si-1, si, p)
			return
		}
	}
	g.drawSet(si)
}

// setOf is the set section si takes.
func (g *sceneG) setOf(si int) int {
	return sceneSetIn(g.group, g.plan.secs[si].role)
}

// sceneSetIn is group's set for sections of role, or 安静's for one not
// drawn yet.
func sceneSetIn(group int, role scene.Role) int {
	if k := sceneGroups[group][role]; sceneDraw[k] != nil {
		return k
	}
	return sceneGroups[0][role]
}

// sceneDraw draws each set; each group's file puts in its own.
var sceneDraw [sceneSets]func(g *sceneG, si int)

// prevSet is the set section si took, in the group shown then.
func (g *sceneG) prevSet(si int) int {
	return sceneSetIn(g.from, g.plan.secs[si].role)
}

// drawPrev draws section si on the set it took.
func (g *sceneG) drawPrev(si int) {
	saved := g.group
	g.group = g.from
	g.drawSet(si)
	g.group = saved
}

// drawSet draws section si on its set.
func (g *sceneG) drawSet(si int) {
	sceneDraw[g.setOf(si)](g, si)
}

// transition draws section from giving way to section to, p of the way.
func (g *sceneG) transition(tr, from, to int, p float64) {
	W, H := g.W, g.H
	if g.still {
		// A crossfade, in place.
		g.drawPrev(from)
		g.withAlpha(eio(p), func() { g.drawSet(to) })
		return
	}
	switch tr {
	case trWipe:
		// The new set comes in behind a slanted accent band, from the left
		// or the right section by section. It is cut straight down the
		// band's middle, which the band covers: a slanted cut would draw
		// the set through a mask made again each frame.
		bw := W * 0.2
		sl := min(0.45, 0.8*bw/H)
		d := float64(1 - 2*(to%2))
		bx := mix(-H*sl/2-1, W+H*sl/2+1.22*bw+1, eio(p))
		mid := bx - bw/2
		g.drawPrev(from)
		cut := ui.Rect{W: f32(max(mid, 0)), H: f32(H)}
		if d < 0 {
			cut.X = f32(W - max(mid, 0))
		}
		g.p.Clip(cut, 0, func() { g.drawSet(to) })
		// From the right, the bands are mirrored: turned half round, which
		// for bands as tall up as down is the same.
		x, rot := W/2+(bx-W/2)*d, -math.Atan(sl)
		if d < 0 {
			rot = math.Pi + math.Atan(sl)
		}
		g.in(sim{x: x, y: H / 2, r: rot, s: 1}, func() {
			g.rect(-bw, -H*2, bw, H*4, g.pal.b)
			g.rect(-bw*1.22, -H*2, bw*0.1, H*4, ui.Hex("#111111"))
		})
	case trGlitch:
		g.drawPrev(from)
		const n = 10
		var xs [n + 1]float64
		for i := 1; i < n; i++ {
			xs[i] = xs[i-1] + W/n*(0.4+rnd(float64(i), 9)*1.2)
		}
		xs[n] = xs[n-1] + W/n
		cols := []ui.Color{g.pal.bg, g.pal.ink, g.pal.slab, white, ui.Hex("#111111")}
		pp := p * 0.85
		// Strips all the way in are drawn together, the new set once.
		run := -1.0
		flush := func(end float64) {
			if run >= 0 {
				g.p.Clip(ui.Rect{X: f32(run), W: f32(end - run), H: f32(H)}, 0, func() { g.drawSet(to) })
				run = -1
			}
		}
		for i := range n {
			a, b := xs[i]*W/xs[n], xs[i+1]*W/xs[n]
			q := (pp - rnd(float64(i), 5)*0.55) / 0.3
			if q >= 1 {
				if run < 0 {
					run = a
				}
				continue
			}
			flush(a)
			if q <= 0 {
				continue
			}
			g.p.Clip(ui.Rect{X: f32(a), W: f32(b - a), H: f32(H)}, 0, func() {
				dx := math.Pow(1-q, 2) * (rnd(float64(i), 6) - 0.5) * W * 0.3
				dy := (rnd(float64(i), 8) - 0.5) * H * 0.08 * (1 - q)
				g.in(sim{x: dx, y: dy, s: 1}, func() { g.drawSet(to) })
				g.rect(a, rnd(float64(i), 7)*H*0.7, b-a, H*(0.15+rnd(float64(i), 4)*0.4), cols[i%len(cols)].Alpha(f32((1-q)*0.85)))
			})
		}
		flush(W)
	case trPull:
		g.drawSet(to)
		a := eio(clamp(p/0.5, 0, 1))
		b := eio(clamp((p-0.4)/0.6, 0, 1))
		s := mix(1, 0.52, a)
		// It is pulled off to the left or the right, section by section.
		d := float64(1 - 2*(to%2))
		// The card is not turned: its edge then cuts it straight, on the
		// stage, rather than through a mask.
		card := sim{x: W/2 + mix(0, -W*1.15, b)*d, y: H/2 + mix(0, -H*0.3, b), s: s}
		g.in(card, func() {
			g.rect(-W/2+16, -H/2+20, W, H, black.Alpha(f32(0.35*a)))
		})
		x0, y0 := card.apply(-W/2, -H/2)
		g.p.Clip(ui.Rect{X: f32(x0), Y: f32(y0), W: f32(W * s), H: f32(H * s)}, 0, func() {
			g.in(card.of(simT(-W/2, -H/2)), func() { g.drawPrev(from) })
		})
		if a > 0.001 {
			g.in(card, func() {
				g.p.Stroke(ui.Rect{X: f32(-W / 2), Y: f32(-H / 2), W: f32(W), H: f32(H)}, ui.Hex("#f4f1ea"), 0, f32(14*a))
			})
		}
	default: // trBlinds
		g.drawPrev(from)
		const n = 9
		bh := H / n
		// Slats all the way open are drawn together, the new set once.
		run := -1.0
		flush := func(end float64) {
			if run >= 0 {
				g.p.Clip(ui.Rect{Y: f32(run), W: f32(W), H: f32(end - run)}, 0, func() { g.drawSet(to) })
				run = -1
			}
		}
		for i := range n {
			q := eio((p - float64(i)*0.045) / (1 - 0.045*(n-1)))
			if q >= 1 {
				if run < 0 {
					run = float64(i) * bh
				}
				continue
			}
			flush(float64(i) * bh)
			if q <= 0 {
				continue
			}
			yc, hh := (float64(i)+0.5)*bh, bh*q
			g.p.Clip(ui.Rect{Y: f32(yc - hh/2 - 0.5*q), W: f32(W), H: f32(hh + q)}, 0, func() { g.drawSet(to) })
			if ea := clamp(min(q, 1-q)/0.12, 0, 1); ea > 0 {
				c := g.pal.b.Alpha(f32(ea))
				g.rect(0, yc-hh/2-1, W, 2, c)
				g.rect(0, yc+hh/2-1, W, 2, c)
			}
		}
		flush(H)
	}
}

// A scenePalette is the colors of the sets, from the cover's: a its
// accent, b a red, bg/ink/slab the loud sets' ground, letters and bands.
type scenePal struct {
	a, b, bg, ink, slab ui.Color
}

func scenePalette(accent ui.Color) scenePal {
	h, s, _ := hslOf(accent)
	s = clamp(s, 0.45, 0.9)
	return scenePal{
		a:    hsl(h, s, 0.6),
		b:    ui.Hex("#c7362f"),
		bg:   hsl(h, s, 0.6),
		ink:  hsl(h+0.55, 0.65, 0.2),
		slab: hsl(h+0.42, 0.7, 0.6),
	}
}

// hslOf returns the hue (0 to 1), saturation and lightness of c.
func hslOf(c ui.Color) (h, s, l float64) {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	mx, mn := max(r, g, b), min(r, g, b)
	l = (mx + mn) / 2
	if mx == mn {
		return 0, 0, l
	}
	d := mx - mn
	if l > 0.5 {
		s = d / (2 - mx - mn)
	} else {
		s = d / (mx + mn)
	}
	switch mx {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h / 6, s, l
}

// hsl is the color of hue h (0 to 1, turning), saturation s, lightness l.
func hsl(h, s, l float64) ui.Color {
	h -= math.Floor(h)
	q := l * (1 + s)
	if l >= 0.5 {
		q = l + s - l*s
	}
	p := 2*l - q
	ch := func(t float64) uint8 {
		t -= math.Floor(t)
		var v float64
		switch {
		case t < 1.0/6:
			v = p + (q-p)*6*t
		case t < 0.5:
			v = q
		case t < 2.0/3:
			v = p + (q-p)*(2.0/3-t)*6
		default:
			v = p
		}
		return uint8(clamp(v*255+0.5, 0, 255))
	}
	return ui.RGB(ch(h+1.0/3), ch(h), ch(h-1.0/3))
}
