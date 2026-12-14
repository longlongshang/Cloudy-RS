package app

import (
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
)

// The desktop lyrics light the line sung as Now Playing does (跟唱高亮,
// lyric_sweep.go): as far as it is sung, through each word and across it.
// Their lines are element trees of their own, with edges of eight copies,
// sliding and standing up, so the line is laid twice rather than painted
// with a shader: in the colors of what is not sung yet, and over it in
// those of what is, cut off where the singing is (deskSwept); standing,
// the character being sung is cut across, down its column (deskColumn).

// deskSweepBands is how many steps the edge between what is sung and what
// is not takes, across sweepFeather ems: each a copy of the line, cut to
// it, in a color between the two.
const deskSweepBands = 3

// deskSungRunes returns how many of the runes of words the singing has
// passed at pos, a fraction of the one being sung: none before the first
// word. The spaces after a word are passed as it ends (lyrics.Inked).
func deskSungRunes(words []lyrics.Word, pos time.Duration) float32 {
	i, f := lyrics.SungAt(words, pos)
	if i < 0 {
		return 0
	}
	n := 0
	for _, w := range words[:i] {
		n += utf8.RuneCountInString(w.Text)
	}
	text := words[i].Text
	if f >= 1 {
		return float32(n + utf8.RuneCountInString(text))
	}
	return float32(n) + float32(f)*float32(utf8.RuneCountInString(text[:lyrics.Inked(text)]))
}

// deskSweepX returns how far across the line of words, laid out in font
// on one row, the singing is at pos, -1 before the first word, and how
// wide its soft edge is (sweepEdge).
func (a *app) deskSweepX(words []lyrics.Word, font ui.Font, pos time.Duration) (x, edge float32) {
	l := a.sweepFor(words, font, 0, 0, false)
	i, f := lyrics.SungAt(words, pos)
	row, x := l.sweepTo(i, f)
	if row < 0 {
		return -1, 0
	}
	return x, sweepEdge(font.Size, l.edgeRoom(i, row, x))
}

// deskSwept lays the line twice, by lay: not lit (0), and over it lit (1)
// as far as at across it, from a little before the line's start, its edge
// in deskSweepBands steps between the two over feather.
func deskSwept(c *ui.Context, at, feather, reach float32, lay func(key any, lit float32) ui.Element) {
	lay("unsung", 0).Absolute().Left(0).Top(0)
	if at < 0 {
		return
	}
	cut := func(key any, x0, x1, lit float32) {
		if x1 <= x0 {
			return
		}
		ui.Box(c.Key(key)).Absolute().Left(x0).Top(0).Bottom(0).Width(x1 - x0).ClipX().PassThrough().Children(func() {
			// Laid as wide as the line, not the cut: never cut short.
			ui.Box(c.Key("whole")).Absolute().Left(-x0).Top(0).Bottom(0).Width(deskSweptRoom).PassThrough().Children(func() {
				lay(key, lit).Absolute().Left(0).Top(0)
			})
		})
	}
	from := at - feather/2
	cut("sung", -reach, from, 1)
	step := feather / deskSweepBands
	for k := range deskSweepBands {
		x0 := from + step*float32(k)
		cut(deskBand(k), x0, x0+step, 1-(float32(k)+0.5)/deskSweepBands)
	}
}

// deskBand keys a step of deskSwept's edge.
type deskBand int

// deskSweptRoom is how wide each copy of deskSwept is laid, past any line:
// cut to the width of its cut, it would be cut short with an ellipsis.
const deskSweptRoom = 1 << 13
