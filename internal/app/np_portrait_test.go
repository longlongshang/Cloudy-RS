package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
)

// npLaidOut opens Now Playing in a view w wide and h high, a song with
// lyrics playing, and gives where its cover and its first line of lyrics
// came out.
func npLaidOut(t *testing.T, w, h int) (a *app, cover, line ui.Rect) {
	t.Helper()
	a = newTestApp()
	a.settings = defaultSettings()
	a.pl.Cue([]netease.Track{{ID: 1, Name: "Copines", Duration: 200000, Artists: []netease.Artist{{Name: "Aya Nakamura"}}, Album: netease.Album{Name: "NAKAMURA"}}})
	var lines []lyrics.Line
	for i := 0; i < 20; i++ {
		lines = append(lines, lyrics.Line{At: time.Duration(i) * 4 * time.Second, Text: fmt.Sprintf("第 %d 句歌词", i)})
	}
	a.pl.SetLyrics(lines)
	a.nowPlaying = true
	old := npCursor
	npCursor = func() mygo.Point { return mygo.Point{X: 10, Y: 10} }
	t.Cleanup(func() { npCursor = old })
	tt := ui.NewTester(a.view, w, h)
	tt.Move(float32(w)/2, float32(h)/2)
	for i := 0; i < 30; i++ {
		tt.Advance(32 * time.Millisecond)
		tt.Frame()
	}
	line, ok := tt.Find("第 0 句歌词")
	if !ok {
		t.Fatalf("%dx%d: no lyrics", w, h)
	}
	return a, a.npSpot.cover, line
}

// On a screen turned on its side the lyrics started level with the cover,
// beside it, in the middle of the window's height: its top half stayed
// empty (#74). Tall, they go under the cover, the width of the view.
func TestNowPlayingTallPutsLyricsUnderCover(t *testing.T) {
	for _, sz := range [][2]int{{912, 1368}, {1597, 2557}} {
		w, h := sz[0], sz[1]
		_, cover, line := npLaidOut(t, w, h)
		if cover.H <= 0 {
			t.Fatalf("%dx%d: no cover", w, h)
		}
		if line.Y < cover.Y+cover.H {
			t.Errorf("%dx%d: lyrics start at %.0f, beside the cover (%.0f to %.0f), not under it", w, h, line.Y, cover.Y, cover.Y+cover.H)
		}
		if line.X > cover.X+cover.W {
			t.Errorf("%dx%d: lyrics at x %.0f, right of the cover's %.0f: not the view's width", w, h, line.X, cover.X+cover.W)
		}
		// The cover at the top, under the tabs, not centered on the height.
		if cover.Y > float32(h)*0.15 {
			t.Errorf("%dx%d: cover at %.0f, not at the top", w, h, cover.Y)
		}
	}
}

// Wide, the lyrics stay beside the cover.
func TestNowPlayingWideKeepsLyricsBesideCover(t *testing.T) {
	_, cover, line := npLaidOut(t, 1180, 780)
	if line.X < cover.X+cover.W {
		t.Errorf("lyrics at x %.0f, not right of the cover's %.0f", line.X, cover.X+cover.W)
	}
}

// A window resized about the threshold does not go between the two layouts
// at every step.
func TestNowPlayingTallHolds(t *testing.T) {
	a := newTestApp()
	steps := []struct {
		w, h float32
		tall bool
	}{
		{1000, 1000, false},
		{1000, 1150, false}, // under npPortraitEnter
		{1000, 1250, true},
		{1000, 1150, true}, // over npPortraitLeave: stays
		{1000, 1050, false},
	}
	for _, s := range steps {
		if got := a.npPortraitView(s.w, s.h); got != s.tall {
			t.Fatalf("%vx%v: tall %v, want %v", s.w, s.h, got, s.tall)
		}
	}
}

// The drum turns the lines before the one sung as it turns those after it:
// a line as far above as another is below comes as far toward the middle,
// as small and as faint, and the farther, the closer packed. Drawn through
// the pane's image, those above crowded onto the line sung while those
// below spread out.
func TestNowPlayingDrumIsEven(t *testing.T) {
	r := npDrumRadius(30, 1, 300)
	// A tall window makes the drum larger, as much at any tilt, and one no
	// taller than it reaches leaves it as it was.
	if npDrumRadius(30, 1, 100) != r {
		t.Fatalf("a short pane changed the drum: %v, want %v", npDrumRadius(30, 1, 100), r)
	}
	tall := npDrumRadius(30, 1, 1200)
	if tall*0.95 < 1199 {
		t.Fatalf("the drum %v does not reach 1200 over the line sung", tall)
	}
	if k1, k2 := tall/r, npDrumRadius(30, 2, 1200)/npDrumRadius(30, 2, 100); abs32(k1-k2) > 0.001 {
		t.Fatalf("tilts grew apart: %v, %v", k1, k2)
	}
	if d := npDrumAt(0, r); d.shift != 0 || d.scale != 1 || d.squash != 1 || d.light != 1 {
		t.Fatalf("the line sung moves: %+v", d)
	}
	last := npDrumAt(0, r)
	for s := float32(40); s < 3*r; s += 40 {
		up, down := npDrumAt(-s, r), npDrumAt(s, r)
		if abs32(up.shift+down.shift) > 0.01 || abs32(up.scale-down.scale) > 1e-4 || abs32(up.light-down.light) > 1e-4 {
			t.Fatalf("at %v: above %+v, below %+v", s, up, down)
		}
		if down.shift > 0 || down.scale > last.scale || down.light > last.light {
			t.Fatalf("at %v: %+v after %+v: not turning away", s, down, last)
		}
		last = down
	}
	if last.light != 0 {
		t.Fatalf("a line past the drum's top shows: %+v", last)
	}
}

// The glow over the line sung was only the words sung so far, a text of its
// own: set centered, as tall, it grew from the middle of the line out, over
// words not sung yet, and it could wrap elsewhere than the line. It is the
// line again, word over word, those to come all but unseen.
func TestNowPlayingGlowIsTheWholeLine(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.NpLight = true
	a.pl.Cue([]netease.Track{{ID: 1, Name: "星星点灯", Duration: 200000}})
	var lines []lyrics.Line
	for i := 0; i < 10; i++ {
		at := time.Duration(i) * 4 * time.Second
		l := lyrics.Line{At: at, Text: "温暖孩子的心", Timed: true}
		for k, r := range []rune(l.Text) {
			s := at + time.Duration(k)*400*time.Millisecond
			l.Words = append(l.Words, lyrics.Word{Text: string(r), Start: s, End: s + 400*time.Millisecond})
		}
		lines = append(lines, l)
	}
	a.pl.SetLyrics(lines)
	a.pl.Seek(8*time.Second + 900*time.Millisecond) // three words sung of six
	a.nowPlaying = true
	old := npCursor
	npCursor = func() mygo.Point { return mygo.Point{X: 10, Y: 10} }
	t.Cleanup(func() { npCursor = old })
	a.more.npPortrait = true
	tt := ui.NewTester(a.view, 912, 1368)
	tt.Move(880, 30)
	for i := 0; i < 20; i++ {
		tt.Advance(32 * time.Millisecond)
		tt.Frame()
	}
	for _, s := range tt.Texts() {
		if s == "温暖孩" || s == "温暖孩子" {
			t.Fatalf("the glow is the words sung alone, %q, not the line", s)
		}
	}
}
