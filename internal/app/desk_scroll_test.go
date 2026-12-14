package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
)

// deskScrollApp plays text as a line too long for the room, sung from 0 to
// 90 s, the next line at 100 s.
func deskScrollApp(text string) *app {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.DeskLyrics = true
	a.pl.Cue([]netease.Track{{ID: 7, Name: "x", Duration: 200000}})
	a.pl.SetLyrics([]lyrics.Line{{Text: text, End: 90 * time.Second}, {At: 100 * time.Second, Text: "And I wake up kind of tired"}})
	return a
}

// A character fading out at the edge of the room a long line slides past
// is clear there, not drawn solid: faded to nothing, its color had no
// alpha, and text in rich text whose color is clear takes the text's own
// color, opaque, so the characters at both edges flashed white as the line
// slid (#357).
func TestDeskScrollEdgesFade(t *testing.T) {
	text := strings.Repeat("I wake up kind of wired and I wake up kind of cold ", 2)
	// Faint there, as it fades, character by character as on the CPU or
	// as one as on the GPU, edged or not. (Edged and faded character by
	// character, those half past the edge still show some.)
	for _, tc := range []struct {
		style string
		asOne bool
		most  uint8
		step  int
	}{{"plain", false, 100, 2}, {"plain", true, 40, 8}, {"outline", true, 40, 8}} {
		style, most := tc.style, tc.most
		deskEffectAlways = false
		defer func() { deskEffectAlways = false }()
		a := deskScrollApp(text)
		a.settings.DeskStyle, a.settings.DeskStill = style, true
		if m, _ := a.deskLines(); !m.scroll {
			t.Fatalf("the line does not slide: %+v", m)
		}
		tt := ui.NewTester(a.deskView, deskW, a.deskLieH())
		checked := 0
		// Along the line, held at each place long enough for the slide to
		// be where the singing is.
		for s := 20; s <= 80; s += tc.step {
			a.pl.Hold(time.Duration(s) * time.Second)
			deskEffectAlways = false // catching up, drawn quickly
			tt.Advance(2 * time.Second)
			deskEffectAlways = tc.asOne
			tt.Frame()
			tt.Frame()
			room, sl := a.deskSlider.room, a.deskSlider
			if room.W <= 0 || sl.off < deskScrollFade || sl.off > sl.run-deskScrollFade {
				continue // near an end, where that edge fades less, to nothing
			}
			checked++
			img := tt.Image()
			for _, x := range []int{int(room.X) + 1, int(room.X+room.W) - 2} {
				for y := int(room.Y); y < int(room.Y+room.H); y++ {
					if c := img.RGBAAt(x, y); c.A > most {
						t.Fatalf("%s at %ds: solid at the room's edge, x %d y %d: %v", style, s, x, y, c)
					}
				}
			}
		}
		if checked < 20/tc.step {
			t.Errorf("%s: the line slid between its ends at only %d places", style, checked)
		}
	}
}

// Faded, a color is never wholly clear, and shown whole it is as it was:
// its alpha was multiplied in twice, and the line sliding was dimmer than
// the same line still.
func TestDeskFaded(t *testing.T) {
	for _, c := range []ui.Color{white, white.Alpha(0.62), ui.RGBA(0, 0, 0, 0.82)} {
		if got := deskFaded(c, 1); got != c {
			t.Errorf("%v shown whole is %v", c, got)
		}
		for _, k := range []float32{0, 0.0005, 0.01} {
			if got := deskFaded(c, k); got.A == 0 || got.A > 3 {
				t.Errorf("%v faded to %v has alpha %d", c, k, got.A)
			}
		}
	}
	if got := deskFaded(ui.Transparent, 1); got.A != 0 {
		t.Errorf("clear became %v", got)
	}
	// The eight copies of an edge, one over another, show about as far as
	// the character, not much further (#357).
	for _, k := range []float32{0.1, 0.3, 0.5, 0.8} {
		a := float64(deskEdgeFaded(white, k).A) / 255
		if all := 1 - math.Pow(1-a, 8); all > float64(k)+0.05 || all < float64(k)-0.05 {
			t.Errorf("faded to %v the edge's copies together show %.2f", k, all)
		}
	}
}

// A long line that has slid leaves, as the next comes, from where it was,
// not from its start cut short with an ellipsis (#357).
func TestDeskSwapKeepsSlide(t *testing.T) {
	text := strings.Repeat("I wake up kind of wired and I wake up kind of cold ", 2)
	a := deskScrollApp(text)
	a.motion = motionFull
	tt := ui.NewTester(a.deskView, deskW, a.deskLieH())
	a.pl.Hold(60 * time.Second)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	tt.Frame()
	slid := a.deskSlider.off
	if slid < 50 {
		t.Fatalf("the line has slid only %v", slid)
	}
	a.pl.Hold(100*time.Second + time.Millisecond)
	tt.Frame()
	s := a.desk.swap
	if s.at.IsZero() || s.old.text != text {
		t.Fatalf("not swapping from the long line: %q at %v", s.old.text, s.at)
	}
	if s.oldOff != slid {
		t.Errorf("the line before leaves slid %v, not %v as it was", s.oldOff, slid)
	}
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
}

// As a long line comes to rest at an end, the characters by that edge
// come to show whole little by little: the fade there was turned off at
// once, and they went from faded to whole in a frame (#357).
func TestDeskScrollFadeEasesOut(t *testing.T) {
	const long, run = 800, 300
	for _, v := range []float32{2, 10, 25, long - 25, long - 10, long - 2} {
		last := deskScrollShows(v, long, run-deskScrollFade-5, run)
		for off := float32(run - deskScrollFade - 5); off <= run; off += 0.1 {
			k := deskScrollShows(v, long, off, run)
			if v > long/2 && (k-last > 0.05 || k < last-0.05) {
				t.Fatalf("a character %v along jumps from %v to %v as the line slides to %v", v, last, k, off)
			}
			last = k
		}
		if v > long/2 && last != 1 {
			t.Errorf("a character %v along shows %v with the line at its end", v, last)
		}
	}
	// And from rest at the start, as it sets off.
	last := deskScrollShows(10, long, 0, run)
	for off := float32(0); off < deskScrollFade+5; off += 0.1 {
		k := deskScrollShows(10, long, off, run)
		if k-last > 0.05 || k < last-0.05 {
			t.Fatalf("the first character jumps from %v to %v as the line sets off, at %v", last, k, off)
		}
		last = k
	}
}

// Edged, a line sliding fades as one toward the room's ends, its
// characters as light as they are whole, only fainter: faded copy by copy,
// the eight copies of a character's edge lay over one another, much darker
// than it, and the characters fading went grey (#357).
func TestDeskScrollFadesAsOne(t *testing.T) {
	deskEffectAlways = true
	defer func() { deskEffectAlways = false }()
	text := strings.Repeat("I wake up kind of wired and I wake up kind of cold ", 2)
	a := deskScrollApp(text)
	a.settings.DeskStyle, a.settings.DeskStill = "outline", true
	tt := ui.NewTester(a.deskView, deskW, a.deskLieH())
	a.pl.Hold(50 * time.Second)
	tt.Advance(2 * time.Second)
	tt.Frame()
	tt.Frame()
	room, sl := a.deskSlider.room, a.deskSlider
	if sl.off < deskScrollFade || sl.off > sl.run-deskScrollFade {
		t.Fatalf("the line is not between its ends: %v of %v", sl.off, sl.run)
	}
	img := tt.Image()
	// The lightest of what is drawn, in a band across the room at x, as it
	// is, not as faint.
	lightest := func(x0, x1 int) (best uint8) {
		for x := x0; x < x1; x++ {
			for y := int(room.Y); y < int(room.Y+room.H); y++ {
				c := img.RGBAAt(x, y)
				if c.A < 24 {
					continue
				}
				best = max(best, uint8(min(255, int(c.G)*255/int(c.A))))
			}
		}
		return best
	}
	whole := lightest(int(room.X+room.W/2)-30, int(room.X+room.W/2)+30)
	for _, band := range [][2]int{{int(room.X) + 12, int(room.X) + 28}, {int(room.X+room.W) - 28, int(room.X+room.W) - 12}} {
		if got := lightest(band[0], band[1]); got+12 < whole {
			t.Errorf("fading at x %d-%d the characters are at most %d light, whole %d", band[0], band[1], got, whole)
		}
	}
}

// Standing, an English line too tall for its column slides, its words
// lying on their side, through the effect that fades it: there they showed
// nothing, only the translation beside them, the line turned off the
// effect's layer (a listener, 1.4.6, with the lyrics made larger).
func TestDeskStandingLatinShows(t *testing.T) {
	deskEffectAlways = true
	defer func() { deskEffectAlways = false }()
	for _, scale := range []float64{1, 1.5} {
		a := newTestApp()
		a.settings = defaultSettings()
		a.settings.DeskLyrics, a.settings.DeskVertical, a.settings.DeskTrans = true, true, true
		a.settings.DeskScale = scale
		a.motion = motionOff
		a.desk.vertical = true
		a.pl.Cue([]netease.Track{{ID: 1, Name: "歌", Duration: 200000}})
		a.pl.SetLyrics([]lyrics.Line{{At: 0, End: 8 * time.Second, Text: "I just wanna hold you tight tonight", Translation: "我只想今晚紧紧抱着你"}, {At: 100 * time.Second, Text: "b"}})
		tt := ui.NewTester(a.deskView, deskVW, deskVH)
		a.pl.Hold(3 * time.Second)
		tt.Advance(2 * time.Second)
		tt.Frame()
		tt.Frame()
		if main, _ := a.deskLines(); !main.scroll {
			t.Fatalf("at %v the line does not slide", scale)
		}
		room := a.deskSlider.room
		img := tt.Image()
		// How much of the column is the line's ink, as light as it is.
		lit := 0
		for x := int(room.X); x < int(room.X+room.W); x++ {
			for y := int(room.Y + room.H/4); y < int(room.Y+room.H*3/4); y++ {
				if c := img.RGBAAt(x, y); c.A > 200 && c.G > 120 {
					lit++
				}
			}
		}
		if lit < 200 {
			t.Errorf("at %v the line standing shows %d light pixels in its column %+v", scale, lit, room)
		}
	}
}
