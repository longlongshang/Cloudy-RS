package app

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
)

// cadenzaTestLine is text as a word-timed line from at, a word for each
// character of Chinese and each spaced word, sung over three seconds.
func cadenzaTestLine(text string, at time.Duration) lyrics.Line {
	var words []string
	cur := ""
	for _, r := range text {
		cur += string(r)
		if r == ' ' || r > 0x2e80 {
			words = append(words, cur)
			cur = ""
		}
	}
	if cur != "" {
		words = append(words, cur)
	}
	l := lyrics.Line{Text: text, At: at, End: at + 4*time.Second, Timed: true}
	step := 3 * time.Second / time.Duration(len(words))
	for i, w := range words {
		l.Words = append(l.Words, lyrics.Word{Text: w, Start: at + step*time.Duration(i), End: at + step*time.Duration(i+1)})
	}
	return l
}

// cadenzaTestTexts are lines short and long, of Chinese and of English.
var cadenzaTestTexts = []string{
	"晚风把路灯一盏一盏点亮",
	"Every little light is calling out your name",
	"我曾经跨过山和大海 也穿过人山人海 我曾经拥有着的一切 转眼都飘散如烟",
	"And I know that you will never ever understand the things I did for you tonight",
	"好",
}

// The words of a line on 心象 rest clear of each other, the hero in the
// middle, and in the same places each time the line is laid out.
func TestCadenzaWordsKeepApart(t *testing.T) {
	for _, text := range cadenzaTestTexts {
		l := cadenzaTestLine(text, 12*time.Second)
		measure := func(s string, f float32) (float32, float32) {
			w := float32(0)
			for _, r := range s {
				if r > 0x2e80 {
					w += f
				} else {
					w += f * 0.55
				}
			}
			return w, f * 1.3
		}
		lay := cadenzaFit(measure, &l, 1200, 700)
		again := cadenzaFit(measure, &l, 1200, 700)
		f := lay.f
		heroes := 0
		for i, p := range lay.places {
			if p != again.places[i] {
				t.Errorf("%q: word %d at %+v, then %+v", text, i, p, again.places[i])
			}
			if p.hero {
				heroes++
				if p.x != 0 || p.y != 0 {
					t.Errorf("%q: the hero is off the middle, at %v, %v", text, p.x, p.y)
				}
			}
		}
		if heroes != 1 {
			t.Errorf("%q: %d heroes", text, heroes)
		}
		// As they rest after they are sung: each its own size.
		for i, p := range lay.places {
			for j := i + 1; j < len(lay.places); j++ {
				q := lay.places[j]
				if strings.TrimSpace(l.Words[i].Text) == "" || strings.TrimSpace(l.Words[j].Text) == "" {
					continue
				}
				ox := min(p.x+p.w*p.scale/2, q.x+q.w*q.scale/2) - max(p.x-p.w*p.scale/2, q.x-q.w*q.scale/2)
				oy := min(p.y+f*p.scale*0.45, q.y+f*q.scale*0.45) - max(p.y-f*p.scale*0.45, q.y-f*q.scale*0.45)
				if ox > 1 && oy > 1 {
					t.Errorf("%q: %q and %q overlap by %.0f×%.0f", text, l.Words[i].Text, l.Words[j].Text, ox, oy)
				}
			}
		}
	}
}

// cadenzaStage is an app showing lines on 心象 in Now Playing, as big as
// size, with a translation along the foot.
func cadenzaStage(lines []lyrics.Line) *app {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.StageStyle = "cadenza"
	a.settings.NpCalm = false
	a.settings.LyricTrans = true
	a.motion = motionFull
	a.nowPlaying = true
	a.npPane = paneStage
	a.pl.Cue([]netease.Track{{ID: 1, Name: "曲", Duration: 180000}})
	a.pl.SetLyrics(lines)
	return a
}

// On 心象 a line, however long, keeps inside the window and above the
// translation along the foot.
func TestCadenzaFitsTheStage(t *testing.T) {
	for _, size := range [][2]int{{1200, 800}, {1600, 900}, {960, 640}} {
		for ti, text := range cadenzaTestTexts {
			at := 10 * time.Second
			l := cadenzaTestLine(text, at)
			l.Translation = "翻译翻译翻译翻译翻译"
			a := cadenzaStage([]lyrics.Line{l, {Text: "下一句歌词在这里", At: at + 10*time.Second, End: at + 12*time.Second}})
			// Every word sung, at its largest or just past it.
			a.pl.Hold(l.Words[len(l.Words)-1].Start + 100*time.Millisecond)
			tt := ui.NewTester(a.view, size[0], size[1])
			for range 3 {
				tt.Frame()
				tt.Advance(300 * time.Millisecond)
			}
			if out := os.Getenv("NM_FRAMES"); out != "" {
				f, _ := os.Create(filepath.Join(out, fmt.Sprintf("cadenza-%dx%d-%d.png", size[0], size[1], ti)))
				png.Encode(f, tt.Image())
				f.Close()
			}
			trans, ok := tt.Find("翻译翻译翻译翻译翻译")
			if !ok {
				t.Fatalf("%v: no translation", size)
			}
			for _, w := range l.Words {
				word := strings.TrimSpace(w.Text)
				if word == "" {
					continue
				}
				r, ok := tt.Find(word)
				if !ok {
					t.Errorf("%v %q: %q does not show", size, text, word)
					continue
				}
				if r.X < 0 || r.X+r.W > float32(size[0]) || r.Y < 0 {
					t.Errorf("%v %q: %q out of the window at %v", size, text, word, r)
				}
				if r.Y+r.H > trans.Y {
					t.Errorf("%v %q: %q down to %v, over the translation at %v", size, text, word, r.Y+r.H, trans.Y)
				}
			}
			// Sung and settled, as drawn, no word runs into another: with
			// the fonts the window has, not only a test's measure (an
			// English line overlapped so in the first test build).
			a.pl.Hold(l.Words[len(l.Words)-1].End + 1500*time.Millisecond)
			tt.Frame()
			seen := map[string]int{}
			for _, w := range l.Words {
				seen[strings.TrimSpace(w.Text)]++
			}
			var rects []ui.Rect
			var names []string
			for word, n := range seen {
				if r, ok := tt.Find(word); ok && n == 1 && word != "" {
					rects, names = append(rects, r), append(names, word)
				}
			}
			for i := range rects {
				for j := i + 1; j < len(rects); j++ {
					p, q := rects[i], rects[j]
					ox := min(p.X+p.W, q.X+q.W) - max(p.X, q.X)
					oy := min(p.Y+p.H, q.Y+q.H) - max(p.Y, q.Y)
					// Lines of text are taller than their letters: half
					// the box down is still clear ink.
					if ox > 2 && oy > min(p.H, q.H)*0.5 {
						t.Errorf("%v %q: %q and %q overlap by %.0f×%.0f", size, text, names[i], names[j], ox, oy)
					}
				}
			}
		}
	}
}

// Seeking to a moment of a line on 心象 shows what playing up to it
// shows: Folia eases each word frame by frame, from where the last frame
// left it; here the ease follows from where playback is.
func TestCadenzaSeekShowsThePlayedFrame(t *testing.T) {
	l := cadenzaTestLine("晚风把路灯一盏一盏点亮", 10*time.Second)
	moment := l.Words[5].Start + 120*time.Millisecond
	frame := func(path []time.Duration) []byte {
		a := cadenzaStage([]lyrics.Line{l})
		tt := ui.NewTester(a.view, 1000, 700)
		for _, pos := range path {
			a.pl.Hold(pos)
			tt.Frame()
		}
		var b bytes.Buffer
		png.Encode(&b, tt.Image())
		return b.Bytes()
	}
	var played []time.Duration
	for pos := l.At - time.Second; pos < moment; pos += 50 * time.Millisecond {
		played = append(played, pos)
	}
	played = append(played, moment)
	if !bytes.Equal(frame(played), frame([]time.Duration{moment})) {
		t.Error("seeking showed another frame than playing to the same moment")
	}
}
