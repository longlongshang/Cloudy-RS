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

// The comments' drawer comes out over the pane rather than take its room:
// the lyrics keep the place and the width they had, the line sung staying
// in sight, and come back to them it goes. It used to narrow the pane the
// lines are set in, which wrapped them anew, moved them to the middle and
// kept the offset of the old wrapping (#56; the user, 2026-12-08).
func TestLyricsStayPutUnderTheDrawer(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.LyricPerspective = false
	a.pl.Cue([]netease.Track{{ID: 1, Name: "一", Duration: 400000}})
	var lines []lyrics.Line
	for i := 0; i < 40; i++ {
		lines = append(lines, lyrics.Line{At: time.Duration(i) * 8 * time.Second,
			Text: fmt.Sprintf("第 %d 句 这是一句很长很长的歌词，在窄的时候会换成两行甚至三行来显示", i)})
	}
	a.pl.SetLyrics(lines)
	a.nowPlaying = true
	old := npCursor
	npCursor = func() mygo.Point { return mygo.Point{} }
	defer func() { npCursor = old }()
	tt := ui.NewTester(a.view, 1400, 860)
	settle := func() {
		for range 8 {
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
		}
	}
	tt.Frame()
	a.pl.Seek(20*8*time.Second + time.Second)
	settle()
	// inSight is where the line sung is, failing when it is not built or
	// not in the view.
	inSight := func(when string) ui.Rect {
		t.Helper()
		r, ok := tt.Find("第 20 句 这是一句很长很长的歌词，在窄的时候会换成两行甚至三行来显示")
		if !ok {
			t.Fatalf("%s: the line sung is not built", when)
		}
		if r.Y < 0 || r.Y+r.H > 860 {
			t.Errorf("%s: the line sung is out of sight at %v", when, r)
		}
		return r
	}
	// The width of the wrapped line is the room the pane gives it, and its
	// height the size the lines are set at: narrower a pane, and it wraps
	// the sooner, smaller type and the shorter line. Where it is down the
	// pane is left out of it: the lyrics go on scrolling as they play.
	stays := func(when string, was ui.Rect) {
		t.Helper()
		r := inSight(when)
		if abs32(r.X-was.X) > 0.5 || abs32(r.W-was.W) > 0.5 || abs32(r.H-was.H) > 0.5 {
			t.Errorf("%s: the line sung is at %v, it was at %v", when, r, was)
		}
	}
	was := inSight("before")
	a.npComments = true
	settle()
	stays("drawer out", was)
	a.npComments = false
	settle()
	stays("drawer back", was)
}
