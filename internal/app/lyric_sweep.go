package app

import (
	"math"
	"sort"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/player"
)

// 跟唱高亮 (#354): the line sung lights from left to right as it is sung,
// through each word and across it, rather than word by word, each word
// brightening as one. Where the singing is comes from the words' times
// (lyrics.SungAt) and where they lie in the line as it is laid out
// (sweepLayout); the line is painted with a shader that lights it up to
// there, with a soft edge (sweepShader), in frames that only paint.

// sweepFeather is how wide the edge between what is sung and what is not
// is, in ems: centered on where the singing is, it lights no more than
// half as much ahead of it.
const sweepFeather = 0.3

// sweepRows is how many rows of a line the shader takes; a line wrapped to
// more lights its rows past these whole as they are reached.
const sweepRows = 8

// A sweepRow is a row of a line laid out: from y0 to y1 down it.
type sweepRow struct{ y0, y1 float32 }

// A sweepSeg is a run of a word's ink on a row, from x0 to x1 across it.
type sweepSeg struct {
	row    int
	x0, x1 float32
}

// sweepKey is what a line's layout depends on.
type sweepKey struct {
	text                    string
	n                       int // words
	width, size, lineHeight float32
	weight                  int
	family                  string
	center                  bool
	spacing                 float32
}

// sweepLayout is a line laid out to be swept: the layout, its rows, and the
// ink of each word, in the order it is sung.
type sweepLayout struct {
	key    sweepKey
	layout *ui.TextLayout
	w, h   float32
	rows   []sweepRow
	words  [][]sweepSeg
}

// layoutSweep lays out the words of a line as a RichText of them shows
// them: wrapped at width, in the font, size, weight and leading given,
// with the letter spacing of Now Playing's lyrics.
func layoutSweep(words []lyrics.Word, font ui.Font, width, spacing float32, center bool) *sweepLayout {
	spans := make([]ui.Span, len(words))
	text := ""
	for i, wd := range words {
		spans[i] = ui.Span{Text: wd.Text, LetterSpacing: spacing}
		text += wd.Text
	}
	shape := ui.TextShape{Width: width}
	if center {
		shape.Align = ui.Center
	}
	l := &sweepLayout{
		key:    sweepKey{text: text, n: len(words), width: width, size: font.Size, lineHeight: font.LineHeight, weight: font.Weight, family: font.Family, center: center, spacing: spacing},
		layout: ui.ShapeRichTextWith(spans, font, shape),
	}
	l.w, l.h = l.layout.Size()

	// Each word's ink, as UTF-16 offsets, as the layout counts them.
	at := 0
	all := ui.TextInputRange{}
	inks := make([]ui.TextInputRange, len(words))
	for i, wd := range words {
		n := len(utf16.Encode([]rune(wd.Text)))
		ink := len(utf16.Encode([]rune(wd.Text[:lyrics.Inked(wd.Text)])))
		inks[i] = ui.TextInputRange{Start: at, End: at + ink}
		at += n
	}
	all.End = at

	// The rows: the rectangles of the whole line, by how far down they are.
	for _, r := range l.layout.SelectionRects(all) {
		if r.H <= 0 {
			continue
		}
		if k := l.rowOf(r.Y + r.H/2); k >= 0 && abs32(l.rows[k].y0+(l.rows[k].y1-l.rows[k].y0)/2-(r.Y+r.H/2)) < r.H/4 {
			l.rows[k].y0, l.rows[k].y1 = min(l.rows[k].y0, r.Y), max(l.rows[k].y1, r.Y+r.H)
			continue
		}
		l.rows = append(l.rows, sweepRow{r.Y, r.Y + r.H})
		sort.Slice(l.rows, func(i, j int) bool { return l.rows[i].y0 < l.rows[j].y0 })
	}

	l.words = make([][]sweepSeg, len(words))
	for i, ink := range inks {
		if ink.End <= ink.Start {
			continue
		}
		for _, r := range l.layout.SelectionRects(ink) {
			if r.W <= 0 {
				continue
			}
			l.words[i] = append(l.words[i], sweepSeg{row: max(l.rowOf(r.Y+r.H/2), 0), x0: r.X, x1: r.X + r.W})
		}
		sort.SliceStable(l.words[i], func(a, b int) bool {
			sa, sb := l.words[i][a], l.words[i][b]
			if sa.row != sb.row {
				return sa.row < sb.row
			}
			return sa.x0 < sb.x0
		})
	}
	return l
}

// sweepFor returns the line of words laid out as layoutSweep lays it out,
// laid out again only when what it depends on changes.
func (a *app) sweepFor(words []lyrics.Word, font ui.Font, width, spacing float32, center bool) *sweepLayout {
	text := ""
	for _, wd := range words {
		text += wd.Text
	}
	key := sweepKey{text: text, n: len(words), width: width, size: font.Size, lineHeight: font.LineHeight, weight: font.Weight, family: font.Family, center: center, spacing: spacing}
	for k, l := range a.sweepLaid {
		if l != nil && l.key == key {
			if k > 0 {
				copy(a.sweepLaid[1:k+1], a.sweepLaid[:k])
				a.sweepLaid[0] = l
			}
			return l
		}
	}
	copy(a.sweepLaid[1:], a.sweepLaid[:len(a.sweepLaid)-1])
	a.sweepLaid[0] = layoutSweep(words, font, width, spacing, center)
	return a.sweepLaid[0]
}

// rowOf returns the row y is in, or nearest, or -1 with none.
func (l *sweepLayout) rowOf(y float32) int {
	best, far := -1, float32(math.MaxFloat32)
	for k, r := range l.rows {
		d := float32(0)
		switch {
		case y < r.y0:
			d = r.y0 - y
		case y > r.y1:
			d = y - r.y1
		}
		if d < far {
			best, far = k, d
		}
	}
	return best
}

// sweepTo returns where in the line the singing is when word i is f of
// the way through: on row, at x across it. Before the first word, row is
// -1; a word with no ink holds at the end of the last before it that has.
func (l *sweepLayout) sweepTo(i int, f float64) (row int, x float32) {
	for ; i >= 0; i, f = i-1, 1 {
		segs := l.words[i]
		if len(segs) == 0 {
			continue
		}
		total := float32(0)
		for _, s := range segs {
			total += s.x1 - s.x0
		}
		to := total * float32(min(max(f, 0), 1))
		for _, s := range segs {
			if w := s.x1 - s.x0; to <= w {
				return s.row, s.x0 + to
			} else {
				to -= w
			}
		}
		last := segs[len(segs)-1]
		return last.row, last.x1
	}
	return -1, 0
}

// edgeRoom returns how much of the ink of word i lies on either side of x
// on row, the less of the two: the soft edge keeps within the word sung,
// narrowing to nothing at its ends, so that a word sung through is lit to
// its last pixel and the next not at all, and it narrows and widens again
// smoothly, never all at once.
func (l *sweepLayout) edgeRoom(i, row int, x float32) float32 {
	if i < 0 || i >= len(l.words) {
		return 0
	}
	for _, s := range l.words[i] {
		if s.row == row && x >= s.x0-0.01 && x <= s.x1+0.01 {
			return max(0, min(x-s.x0, s.x1-x))
		}
	}
	return 0
}

// sweepEdge is how wide the soft edge is, in DIPs, for a line of size
// with room on either side of the singing (edgeRoom).
func sweepEdge(size, room float32) float32 {
	return max(min(size*sweepFeather, 2*room), 0.5)
}

// fills returns, for each row the shader takes, how far across it the line
// is lit: all of the rows before row, to x on it, and none after. The
// shader's rows are split halfway between the rows' boundaries, so that
// a pixel of a glyph reaching past its row's box is of its row still.
func (l *sweepLayout) fills(row int, x float32) (bounds, fill [sweepRows]float32) {
	const far = 1e6
	for k := range sweepRows {
		bounds[k], fill[k] = far, -far
	}
	for k, r := range l.rows {
		if k >= sweepRows {
			break
		}
		if k+1 < len(l.rows) {
			bounds[k] = (r.y1 + l.rows[k+1].y0) / 2
		}
		switch {
		case k < row:
			fill[k] = far
		case k == row:
			fill[k] = x
		}
	}
	// Past the shader's rows, the last it takes stands for them all.
	if row >= sweepRows {
		fill[sweepRows-1] = far
	}
	return
}

// sweepShader lights text Bright as far as it is sung on its row, and
// Dim past that, across an edge Feather wide centered on the singing.
// Bounds are where each row ends, down the box; Fill how far across each
// is sung.
var sweepShader = sync.OnceValue(func() *shader.Shader {
	return shader.MustCompile(`package main

var Bounds [8]float
var Fill [8]float
var Feather float
var Dim vec4
var Bright vec4
var SwellRow float
var SwellX vec2
var Swell float
var Trail float
var Rest float
var Row float
var RowFill float
var PrevEnd float

func Fragment(dst vec4, pos vec2) vec4 {
	fill := Fill[7]
	row := 7.0
	for k := 7; k >= 0; k-- {
		if pos.y < Bounds[k] {
			fill = Fill[k]
			row = float(k)
		}
	}
	t := clamp((fill-pos.x)/Feather+0.5, 0.0, 1.0)
	c := mix(Dim, Bright, t)
	if Trail > 0.0 {
		// Brightest where it is sung, fading to Rest behind: how far
		// behind along the row sung, and on the row before it on from
		// that row's end, for a line wrapping as it is sung.
		d := 1000000.0
		if abs(row-Row) < 0.5 {
			d = max(fill-pos.x, 0.0)
		} else if abs(row-(Row-1.0)) < 0.5 {
			d = RowFill + max(PrevEnd-pos.x, 0.0)
		}
		c.a *= mix(1.0, mix(Rest, 1.0, exp(-d/Trail)), t)
	}
	if abs(row-SwellRow) < 0.5 && pos.x >= SwellX.x && pos.x <= SwellX.y {
		c.a = min(c.a+Swell*t, 1.0)
	}
	return vec4(c.rgb*c.a, c.a)
}
`)
})

// paintSweep paints line l with its corner at (x, y), lit as far as row and
// x across it: bright up to there, dim past it. On the GPU the edge is
// soft (sweepShader); elsewhere, where a shader runs pixel by pixel on the
// CPU, far too slow for every frame, the line is painted twice, dim and
// then bright clipped to what is sung, its edge hard but as far along.
func paintSweep(p *ui.Painter, l *sweepLayout, at ui.Point, row int, x float32, sp sweepPaint) {
	if l == nil || l.layout == nil {
		return
	}
	dim, bright := sp.dim, sp.bright
	if p.Accelerated() || sweepShaderAlways {
		// The box the shader fills reaches past the line by a size all
		// round, for the glyphs reaching past its rows; its positions are
		// moved as far.
		pad := l.key.size
		box := ui.Rect{X: at.X - pad, Y: at.Y - pad, W: max(l.w, 1) + 2*pad, H: max(l.h, 1) + 2*pad}
		bounds, fill := l.fills(row, x)
		for k := range bounds {
			bounds[k] += pad
			fill[k] += pad
		}
		sweepShader().Fill(p, box, shader.Options{Uniforms: map[string]any{
			"Bounds":   bounds[:],
			"Fill":     fill[:],
			"Feather":  max(sp.feather, 0.5),
			"Dim":      dim,
			"Bright":   bright,
			"SwellRow": float32(sp.swellRow),
			"SwellX":   []float32{sp.swellX0 + pad, sp.swellX1 + pad},
			"Swell":    sp.swell,
			"Trail":    sp.trail,
			"Rest":     sp.rest,
			"Row":      float32(min(row, sweepRows-1)),
			"RowFill":  x + pad,
			"PrevEnd":  l.rowEnd(row-1) + pad,
		}}, func() { p.TextLayout(l.layout, at.X, at.Y, white) })
		return
	}
	if dim.A > 0 {
		// None is no color, which would paint in the color of text.
		p.TextLayout(l.layout, at.X, at.Y, dim)
	}
	if row < 0 {
		return
	}
	// Generous boxes around each row, that the glyphs reaching past it are
	// whole: from halfway to the row before to halfway to the next.
	for k, r := range l.rows {
		if k > row {
			break
		}
		top, foot := at.Y-l.h, at.Y+l.h*2
		if k > 0 {
			top = at.Y + (l.rows[k-1].y1+r.y0)/2
		}
		if k+1 < len(l.rows) {
			foot = at.Y + (r.y1+l.rows[k+1].y0)/2
		}
		right := at.X + l.w + l.key.size
		if k == row {
			right = at.X + x
		}
		p.Clip(ui.Rect{X: at.X - l.key.size, Y: top, W: right - at.X + l.key.size, H: foot - top}, 0, func() {
			p.TextLayout(l.layout, at.X, at.Y, bright)
		})
	}
}

// sweepShaderAlways sweeps with the shader on the CPU too, for the tests
// that draw it.
var sweepShaderAlways bool

// lyricClock is where the music is, as the lyrics are lit: the player's
// position, which moves in steps of what the output takes at a time, 10 ms
// and, as it wakes, now and then two or three of them at once, followed
// smoothly. Each frame it goes on by the time gone since the last, and
// makes up a part of how far that is from the player's position; it jumps
// to it, rather, when that is far off, as after a seek, a song changing
// or the output stalling. Paused, it is the player's position.
type lyricClock struct {
	at     time.Time
	shown  time.Duration
	of     int64 // the song
	before time.Duration
}

// lyricClockJump is how far off the player's position the clock may be
// and still follow it smoothly.
const lyricClockJump = 60 * time.Millisecond

// lyricClockCatch is how fast the clock makes up how far off it is: in
// that much time, about two thirds of it.
const lyricClockCatch = 80 * time.Millisecond

// read returns where the music is at now, shift added, as the player is at
// pos.
func (k *lyricClock) read(now time.Time, pos time.Duration, song int64, playing bool, speed float64) time.Duration {
	if now.Equal(k.at) && song == k.of {
		return k.shown
	}
	dt := now.Sub(k.at)
	switch {
	case !playing || k.at.IsZero() || song != k.of || dt <= 0 || dt > 250*time.Millisecond:
		k.shown = pos
	default:
		guess := k.shown + time.Duration(float64(dt)*max(speed, 0))
		off := pos - guess
		if off > lyricClockJump || off < -lyricClockJump {
			k.shown = pos
		} else {
			take := 1 - math.Exp(-float64(dt)/float64(lyricClockCatch))
			next := guess + time.Duration(float64(off)*take)
			// Only on: a step back of a few milliseconds would be seen.
			k.shown = max(next, k.shown)
		}
	}
	k.at, k.of = now, song
	return k.shown
}

// lyricNow is where the music playing is, as the lyrics are lit, at the
// frame's time now.
func (a *app) lyricNow(now time.Time, pl *player.Player) time.Duration {
	return a.lyricNowOn(&a.lyricClock, now, pl)
}

// lyricNowOn is lyricNow followed by clock k.
func (a *app) lyricNowOn(k *lyricClock, now time.Time, pl *player.Player) time.Duration {
	if pl == nil {
		return a.sweepPosFixed // in tests
	}
	pos := pl.Position()
	var id int64
	if tr := pl.Current(); tr != nil {
		id = tr.ID
		pos += a.lyricShift(id)
	}
	return k.read(now, pos, id, pl.Playing(), pl.Speed())
}

// sweepPaint is how a line swept is painted: dim past the singing and
// bright up to it, and, with swell, that much more alpha over the ink of a
// word held, from swellX0 to swellX1 across row swellRow, as far as it is
// sung (wordHeld). On the CPU there is no swell.
type sweepPaint struct {
	dim, bright      ui.Color
	feather          float32 // the soft edge's width (sweepEdge)
	swellRow         int
	swellX0, swellX1 float32
	swell            float32
	// trail, if above 0, fades what is lit behind the singing to rest of
	// its light, by half about every 0.7 trail across.
	trail, rest float32
}

// rowEnd is how far across row k the line's words reach: 0 for none.
func (l *sweepLayout) rowEnd(k int) float32 {
	end := float32(0)
	for _, segs := range l.words {
		for _, s := range segs {
			if s.row == k {
				end = max(end, s.x1)
			}
		}
	}
	return end
}

// npLyricSpacing is the letter spacing of Now Playing's lyrics.
const npLyricSpacing = -0.4

// sweepFont is the font Now Playing's lyrics of style st are set in.
func (a *app) sweepFont(st linesStyle) ui.Font {
	return ui.Font{Family: a.lyricFamily(), Size: st.size, Weight: st.weight, LineHeight: st.lineHeight}
}

// sweepLaidIn returns line l laid out in r, as Now Playing's lyrics of
// style st set it, and where in it the singing is at the frame's time.
func (a *app) sweepLaidIn(p *ui.Painter, r ui.Rect, l lyrics.Line, st linesStyle) (lay *sweepLayout, row int, x float32, pos time.Duration, i int) {
	pos = a.lyricNow(p.Now(), a.pl)
	// Laid out a little wider than its box, which is as wide as its widest
	// row: at the box's width exactly, rounding could wrap it once more.
	lay = a.sweepFor(l.Words, a.sweepFont(st), r.W+0.5, npLyricSpacing, st.center)
	var f float64
	i, f = lyrics.SungAt(l.Words, pos)
	row, x = lay.sweepTo(i, f)
	if a.pl != nil && a.pl.Playing() {
		p.AnimationFrameRate(a.sweepRate())
	}
	return
}

// The rates the line sung lights further at, frames a second: as smooth at
// 60 as at a display's 144 or 240, where each frame of it cost as much
// again; and lower while glass lies over Now Playing, which blurs again
// what changes under it each frame (an RX580 at 100%, 1.5.0).
const (
	sweepFPS        = 60
	sweepCoveredFPS = 30
)

// sweepRate is how often the line sung is drawn again while it plays.
func (a *app) sweepRate() float32 {
	if a.npCommentsOut() || a.dialogsUp > 0 || a.menu.open {
		return sweepCoveredFPS
	}
	return sweepFPS
}

// paintLineSung paints the line sung, l, in r, lit as far as it is sung.
func (a *app) paintLineSung(p *ui.Painter, r ui.Rect, l lyrics.Line, st linesStyle) {
	lay, row, x, _, i := a.sweepLaidIn(p, r, l, st)
	// Centered, the layout is half its extra width further right.
	at := ui.Point{X: r.X, Y: r.Y}
	if st.center {
		at.X -= 0.25
	}
	paintSweep(p, lay, at, row, x, sweepPaint{dim: white.Alpha(0.38), bright: white, feather: sweepEdge(st.size, lay.edgeRoom(i, row, x))})
}

// rowStart is how far across row k the line's words begin: 0 for none.
func (l *sweepLayout) rowStart(k int) float32 {
	start, any := float32(0), false
	for _, segs := range l.words {
		for _, s := range segs {
			if s.row == k && (!any || s.x0 < start) {
				start, any = s.x0, true
			}
		}
	}
	return start
}
