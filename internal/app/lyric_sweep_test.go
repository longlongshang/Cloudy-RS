package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
)

func sweepWords(texts ...string) []lyrics.Word {
	out := make([]lyrics.Word, len(texts))
	for i, t := range texts {
		out[i] = lyrics.Word{Text: t, Start: time.Duration(i) * time.Second, End: time.Duration(i+1) * time.Second}
	}
	return out
}

// The singing moves through each word and across it, left to right and
// row by row, never back, over a line wrapped to two rows.
func TestSweepMovesOn(t *testing.T) {
	words := sweepWords("Why ", "do ", "the ", "stars ", "shine ", "so ", "bright ", "tonight")
	l := layoutSweep(words, ui.Font{Size: 40, Weight: 800, LineHeight: 1.25}, 260, npLyricSpacing, false)
	if len(l.rows) < 2 {
		t.Fatalf("want the line wrapped, got %d rows", len(l.rows))
	}
	lastRow, lastX := -1, float32(-1)
	for i := range words {
		for f := 0.0; f <= 1; f += 0.05 {
			row, x := l.sweepTo(i, f)
			if row < lastRow || (row == lastRow && x < lastX-0.01) {
				t.Fatalf("word %d at %.2f: went back to row %d x %.1f from row %d x %.1f", i, f, row, x, lastRow, lastX)
			}
			lastRow, lastX = row, x
		}
	}
	if lastRow != len(l.rows)-1 {
		t.Errorf("the line sung through ends on row %d of %d", lastRow, len(l.rows))
	}
}

// A word's space is not swept with it: its letters are lit through as it
// ends, not a space's width before.
func TestSweepLeavesSpaces(t *testing.T) {
	words := sweepWords("hello ", "world")
	l := layoutSweep(words, ui.Font{Size: 40, Weight: 800, LineHeight: 1.25}, 0, npLyricSpacing, false)
	_, end := l.sweepTo(0, 1)
	_, start := l.sweepTo(1, 0)
	alone := layoutSweep(sweepWords("hello"), ui.Font{Size: 40, Weight: 800, LineHeight: 1.25}, 0, npLyricSpacing, false)
	if abs32(end-alone.w) > 1 {
		t.Errorf("hello sung through at x %.1f, its letters end at %.1f", end, alone.w)
	}
	if start <= end+2 {
		t.Errorf("world starts at %.1f, not past the space after hello at %.1f", start, end)
	}
	// Half through hello is half its letters' width, the space left out.
	if _, half := l.sweepTo(0, 0.5); abs32(half-end/2) > 1 {
		t.Errorf("half through hello at x %.1f, want %.1f", half, end/2)
	}
}

// Rows before the singing are lit whole, its row as far as it is, and the
// rows after it not at all.
func TestSweepFills(t *testing.T) {
	l := &sweepLayout{rows: []sweepRow{{0, 50}, {50, 100}, {100, 150}}}
	bounds, fill := l.fills(1, 42)
	if bounds[0] != 50 || bounds[1] != 100 {
		t.Errorf("bounds %v", bounds[:3])
	}
	if fill[0] < 1e5 || fill[1] != 42 || fill[2] > -1e5 {
		t.Errorf("fills %v, want all, 42, none", fill[:3])
	}
	if _, fill := l.fills(-1, 0); fill[0] > -1e5 {
		t.Errorf("before the first word row 0 is lit to %v", fill[0])
	}
}

// The clock follows the player's position in steps smoothly, jumps to it
// when far off, and holds it paused.
func TestLyricClock(t *testing.T) {
	var k lyricClock
	t0 := time.Unix(1000, 0)
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	// The player's position moves 10 ms at a time; frames come every 7 ms.
	shown := k.read(t0, ms(5000), 1, true, 1)
	last := shown
	for n := 1; n <= 300; n++ {
		now := t0.Add(ms(7 * n))
		pos := ms(5000 + (7*n)/10*10)
		shown = k.read(now, pos, 1, true, 1)
		if shown < last {
			t.Fatalf("frame %d: went back from %v to %v", n, last, shown)
		}
		if d := shown - ms(5000+7*n); d > ms(15) || d < -ms(15) {
			t.Fatalf("frame %d: %v off the music", n, d)
		}
		if step := shown - last; step > ms(12) {
			t.Fatalf("frame %d: a step of %v, not smooth", n, step)
		}
		last = shown
	}
	// A seek: at once.
	now := t0.Add(ms(7 * 301))
	if got := k.read(now, ms(60000), 1, true, 1); got != ms(60000) {
		t.Errorf("after a seek: %v", got)
	}
	// Paused: the player's position, as it is.
	if got := k.read(now.Add(ms(7)), ms(60010), 1, false, 1); got != ms(60010) {
		t.Errorf("paused: %v", got)
	}
	// Another song: its position.
	if got := k.read(now.Add(ms(14)), ms(20), 2, true, 1); got != ms(20) {
		t.Errorf("another song: %v", got)
	}
}

// The line sung is bright up to where it is sung and dim past it, as
// drawn on the CPU and with the shader.
func TestPaintLineSung(t *testing.T) {
	for _, shaded := range []bool{false, true} {
		sweepShaderAlways = shaded
		line := lyrics.Line{Text: "WWWWWWWW", Timed: true, Words: []lyrics.Word{{Text: "WWWWWWWW", Start: 0, End: 2 * time.Second}}}
		a := &app{sweepPosFixed: time.Second}
		st := linesStyle{size: 40, weight: 800, lineHeight: 1.25}
		tt := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(ui.RGB(0, 0, 0))
			ui.Box(c).Absolute().Left(20).Top(20).Draw(func(p *ui.Painter, r ui.Rect) {
				lay := a.sweepFor(line.Words, a.sweepFont(st), 0, npLyricSpacing, false)
				a.paintLineSung(p, ui.Rect{X: r.X, Y: r.Y, W: lay.w, H: lay.h}, line, st)
			}).Width(600).Height(80)
		}, 640, 120)
		img := tt.Image()
		lay := a.sweepLaid[0]
		brightest := func(x0, x1 float32) uint8 {
			var m uint8
			for y := 20; y < 20+int(lay.h); y++ {
				for x := 20 + int(x0); x < 20+int(x1); x++ {
					m = max(m, img.RGBAAt(x, y).R)
				}
			}
			return m
		}
		left, right := brightest(lay.w*0.1, lay.w*0.4), brightest(lay.w*0.6, lay.w*0.9)
		if left < 230 || right > 120 || right < 60 {
			t.Errorf("shader %v: sung part at %d, the rest at %d; want bright and dim", shaded, left, right)
		}
	}
	sweepShaderAlways = false
}

// The line sung is drawn at most 60 times a second, at the display's own
// rate no longer, and 30 under glass over Now Playing: the comments'
// drawer, a dialog or a menu, which blur again what changes under them.
func TestSweepRate(t *testing.T) {
	a := newTestApp()
	if got := a.sweepRate(); got != sweepFPS {
		t.Fatalf("nothing over the lyrics: %v a second, want %v", got, sweepFPS)
	}
	for name, cover := range map[string]func(*app){
		"comments": func(a *app) { a.npComments, a.npPane = true, paneLyrics },
		"dialog":   func(a *app) { a.dialogsUp = 1 },
		"menu":     func(a *app) { a.menu.open = true },
	} {
		a := newTestApp()
		cover(a)
		if got := a.sweepRate(); got != sweepCoveredFPS {
			t.Errorf("%s over the lyrics: %v a second, want %v", name, got, sweepCoveredFPS)
		}
	}
	// The drawer kept for another pane, away from the lyrics, covers none.
	a.npComments, a.npPane = true, paneQueue
	if got := a.sweepRate(); got != sweepFPS {
		t.Errorf("comments kept beside the queue: %v a second, want %v", got, sweepFPS)
	}
}
