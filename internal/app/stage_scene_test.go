package app

import (
	"bytes"
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/scene"
)

// A song is cut into sections end to end, each opening on a shot of no
// words, and every word of its lines is in one shot, the shots of a
// section in the order they come.
func TestSceneShots(t *testing.T) {
	a, _, _ := playingApp()
	lines, _ := a.pl.Lyrics()
	p := planScene(lines, 200*time.Second)
	if len(p.secs) < 3 {
		t.Fatalf("%d sections, want the song cut into several", len(p.secs))
	}
	words := 0
	for si, s := range p.secs {
		if si > 0 && s.start != p.secs[si-1].end {
			t.Errorf("section %d starts at %v, the one before ends at %v", si, s.start, p.secs[si-1].end)
		}
		if !s.shots[0].bridge {
			t.Errorf("section %d opens on a shot of words", si)
		}
		for i, sh := range s.shots {
			words += len(sh.words)
			if i > 0 && sh.at <= s.shots[i-1].at {
				t.Errorf("section %d: shot %d comes in at %v, before the one before it", si, i, sh.at)
			}
			if sh.hd <= 0 || sh.next < sh.at {
				t.Errorf("section %d: shot %d from %v to %v gives way in %v", si, i, sh.at, sh.next, sh.hd)
			}
		}
	}
	want := 0
	for i := range lines {
		want += len(sceneWords(&lines[i]))
	}
	if words != want {
		t.Errorf("the shots hold %d words, the lines %d", words, want)
	}
	if p.secs[len(p.secs)-1].end != 200 {
		t.Errorf("the last section ends at %v, the song at 200", p.secs[len(p.secs)-1].end)
	}
}

// A line is cut at its words into one shot if short, two or three if
// long, and a shot doesn't start on a particle.
func TestSceneCuts(t *testing.T) {
	cases := []struct {
		text  string
		shots int
	}{
		{"晚风", 1},
		{"晚风把路灯一盏一盏点亮", 2},
		{"我在人群里慢慢走向你却不敢开口说出那一句话", 3},
		{"Every little light is calling out your name", 2},
		{"Makin' it right, oh", 2},
	}
	for _, c := range cases {
		l := lyrics.Line{At: 0, End: 5 * time.Second, Text: c.text}
		l.Words = lyrics.SpreadWords(c.text, l.At, l.End)
		ws := sceneWords(&l)
		cuts := shotCuts(ws)
		if len(cuts) != c.shots {
			t.Errorf("%q: %d shots, want %d", c.text, len(cuts), c.shots)
		}
		for _, w := range ws {
			if !hasLetter(w.text) {
				t.Errorf("%q: %q is a word of its own", c.text, w.text)
			}
		}
		for _, at := range cuts[:len(cuts)-1] {
			if ws[at].part {
				t.Errorf("%q: a shot starts on %q", c.text, ws[at].text)
			}
		}
	}
}

// The stage is a function of where the song is: the same position draws
// the same frame, whatever was drawn before it, in each group, its
// transitions too, in full motion and still.
func TestSceneSameFrame(t *testing.T) {
	a, _, _ := playingApp()
	lines, _ := a.pl.Lyrics()
	plan := planScene(lines, 200*time.Second)
	// Sections in turn quiet and loud, for each change to be drawn.
	for i := range plan.secs {
		plan.secs[i].role = scene.Role(i % 2 * 2)
	}
	var sp sceneSprites
	at, group, still, off := 0.0, 0, false, false
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Draw(func(p *ui.Painter, r ui.Rect) {
			plan.size(float64(r.W), float64(r.H), "", 1)
			g := &sceneG{p: p, W: float64(r.W), H: float64(r.H), a: 1, t: at, still: still, off: off,
				plan: plan, group: group, from: group, lyricA: 1, pal: scenePalette(ui.RGB(90, 140, 220)), art: &artwork{}, sp: &sp, beat: 1}
			g.frame()
		})
	}, 480, 320)
	frame := func(t float64) *image.RGBA {
		at = t
		tt.Frame()
		im := *tt.Image()
		im.Pix = bytes.Clone(im.Pix)
		return &im
	}
	for _, still = range []bool{false, true} {
		off = false
		for group = range sceneGroupNames {
			var times []float64
			for _, s := range plan.secs {
				times = append(times, s.start+0.3, s.start+3)
			}
			// Once over first: the glyphs a font falls back to load as
			// they are first drawn.
			for _, x := range times {
				frame(x)
			}
			first := make([]*image.RGBA, len(times))
			for i, x := range times {
				first[i] = frame(x)
			}
			if pixelsApart(first[0], first[1], 0) == 0 {
				t.Errorf("group %d, still %v: the stage stood still across a section", group, still)
			}
			for i := len(times) - 1; i >= 0; i-- {
				// The rasterizer may shade a few edge pixels apart.
				if n := pixelsApart(first[i], frame(times[i]), 0); n > 16 {
					t.Errorf("group %d, still %v: %.1f s drew another frame the second time: %d pixels apart", group, still, times[i], n)
				}
			}
		}
	}
}

// The style menu sets the song's group and its artist's, and takes them
// back.
func TestSceneMenu(t *testing.T) {
	defer func(o [4]bool) { sceneOpen = o }(sceneOpen)
	sceneOpen = [4]bool{true, true, true, true}
	a, tt, _ := playingApp()
	a.nowPlaying, a.npPane = true, paneStage
	a.settings.StageStyle = "scene"
	a.more.wiki = wikiState{track: 7} // none to fetch
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if err := tt.Click("律动效果"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if err := chooseItem(tt, "这首用", "复古纸感"); err != nil {
		t.Fatalf("%v; the menu shows %q", err, tt.Texts())
	}
	if g, ok := a.settings.SceneSong[7]; !ok || g != 1 {
		t.Errorf("chose 复古纸感 for the song: %v", a.settings.SceneSong)
	}
	tr := a.pl.Current()
	if g, ok := a.sceneOwnGroup(tr); !ok || g != 1 {
		t.Errorf("the song's own group is %d, %v", g, ok)
	}
	tt.Frame()
	if err := tt.Click("律动效果"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	auto := "自动（" + sceneGroupNames[a.scene.pick.chosen] + "）"
	if err := chooseItem(tt, "这首用", auto); err != nil {
		t.Fatalf("%v; no 自动 in %q", err, tt.Texts())
	}
	if _, ok := a.settings.SceneSong[7]; ok {
		t.Errorf("chose 自动: the song keeps %v", a.settings.SceneSong)
	}
}

// A group not open yet is neither chosen, nor kept as a song's own, nor
// offered; with one group open the menu names none.
func TestSceneOpenGroups(t *testing.T) {
	defer func(o [4]bool) { sceneOpen = o }(sceneOpen)
	sceneOpen = [4]bool{1: true}
	for g := range sceneOpen {
		if got := sceneOffered(g); got != 1 {
			t.Errorf("group %d is offered as %d", g, got)
		}
	}
	a, _, _ := playingApp()
	a.settings.SceneSong = map[int64]int{7: 0}
	if g, ok := a.sceneOwnGroup(a.pl.Current()); ok {
		t.Errorf("安静 saved for the song while closed: its own group is %d", g)
	}
	if m := a.sceneMenu(); m != nil {
		t.Errorf("one group open, the menu offers %v", m)
	}
	sceneOpen[3] = true
	m := a.sceneMenu()
	if len(m) == 0 || len(m[0].sub[0]) != 3 {
		t.Fatalf("two groups open, the menu offers %v", m)
	}
}

// BenchmarkSceneFrame is a frame of 换景 in a line, on each group's sets.
func BenchmarkSceneFrame(b *testing.B) {
	for _, style := range []string{"", "scene"} {
		b.Run("style="+style, func(b *testing.B) {
			a, tt, _ := playingApp()
			a.nowPlaying, a.npPane = true, paneStage
			a.settings.StageStyle = style
			a.more.wiki = wikiState{track: 7} // none to fetch
			a.pl.Seek(12 * time.Second)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			b.ResetTimer()
			for i := range b.N {
				a.pl.Seek(12*time.Second + time.Duration(i%60)*50*time.Millisecond)
				tt.Frame()
			}
		})
	}
}

// A last line on the song's last second, a group saved out of range, and
// a song with no lines draw without a fault.
func TestSceneEdges(t *testing.T) {
	var lines []lyrics.Line
	for i, x := range []string{"一", "二", "三"} {
		l := lyrics.Line{At: time.Duration(i) * time.Second, End: time.Duration(i+1) * time.Second, Text: x}
		l.Words = lyrics.SpreadWords(x, l.At, l.End)
		lines = append(lines, l)
	}
	for _, p := range []*scenePlan{planScene(lines, 2*time.Second), planScene(nil, 30*time.Second)} {
		for _, s := range p.secs {
			for _, sh := range s.shots {
				if !(sh.hd > 0) {
					t.Errorf("a shot gives way in %v", sh.hd)
				}
			}
		}
		var sp sceneSprites
		at := 0.0
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Draw(func(pt *ui.Painter, r ui.Rect) {
				p.size(float64(r.W), float64(r.H), "", 1)
				g := &sceneG{p: pt, W: float64(r.W), H: float64(r.H), a: 1, t: at, plan: p, lyricA: 1,
					pal: scenePalette(ui.RGB(200, 80, 90)), art: &artwork{}, sp: &sp, beat: 1}
				g.frame()
			})
		}, 240, 160)
		for _, at = range []float64{0, 0.5, 1, 1.5, 1.99, 2} {
			tt.Frame()
		}
	}
	a, _, _ := playingApp()
	a.settings.SceneSong = map[int64]int{7: 4}
	a.settings.SceneArtist = map[int64]int{}
	if g, ok := a.sceneOwnGroup(a.pl.Current()); ok {
		t.Errorf("group 4 saved for the song: its own group is %d", g)
	}
}
