package app

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
)

// With NM_FRAMES set, saves the home page's calendar at rest and under the
// pointer over pages of several colors, light and dark, for looking at it.
func TestDeckLookFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("set NM_FRAMES to a directory to save frames")
	}
	for _, sc := range []struct {
		name    string
		dark    bool
		playing [2]string // the cover playing, which colors the page; none
		daily   [2]string
	}{
		{"light-blue", false, [2]string{"#1f56c0", "#7fa8e8"}, [2]string{"#c8445a", "#f2a6b4"}},
		{"light-warm", false, [2]string{"#e2c2ae", "#9c6f5e"}, [2]string{"#c8445a", "#f2a6b4"}},
		{"light-none", false, [2]string{}, [2]string{"#2a9fb4", "#a6e0ea"}},
		{"dark-blue", true, [2]string{"#1f56c0", "#7fa8e8"}, [2]string{"#c8445a", "#f2a6b4"}},
		{"dark-green", true, [2]string{"#2f7a4a", "#9fd3a8"}, [2]string{"#dba23a", "#f6dc9c"}},
		{"dark-none", true, [2]string{}, [2]string{"#c8445a", "#f2a6b4"}},
	} {
		a := newTestApp()
		accentHome(a)
		a.profile = &netease.Profile{UserID: 1, Nickname: "听众"}
		a.settings.DeckOff = []string{"fm", "radar", "week"}
		cover := func(url string, c [2]string) {
			img := deckLookCover(ui.Hex(c[0]), ui.Hex(c[1]))
			art := &artwork{bmp: ui.NewBitmap(img), backdrop: ui.NewBitmap(img), tint: ui.Hex(c[0]), palette: []ui.Color{ui.Hex(c[0]).Mix(ui.Hex(c[1]), 0.4)}, light: meanLight(img), used: time.Now(), size: 1}
			for _, key := range []string{netease.Sized(url, 600), netease.Sized(url, 600) + "#backdrop"} {
				a.art.add(key, art)
			}
		}
		a.daily = nil
		for i, c := range [][2]string{sc.daily, {"#3f5f86", "#a8c4dc"}, {"#e7b5c8", "#f6e4ea"}} {
			url := fmt.Sprintf("daily-%d", i)
			cover(url, c)
			a.daily = append(a.daily, netease.Track{ID: int64(1 + i), Name: fmt.Sprintf("第%d首", i+1), Duration: 200000, Artists: []netease.Artist{{Name: "歌手"}}, Album: netease.Album{PicURL: url}})
		}
		var songs []netease.Track
		for i := range 4 {
			url := fmt.Sprintf("style-%d", i)
			cover(url, [2]string{"#4e9e60", "#bfe3c6"})
			songs = append(songs, netease.Track{ID: int64(100 + i), Name: fmt.Sprintf("风格 %d", i), Duration: 200000, Album: netease.Album{PicURL: url}})
		}
		a.style.songs = netease.StyleSongs{Songs: songs, Picked: netease.StyleCategory{ID: 1000, Tags: []netease.StyleTag{{ID: 1, Name: "R&B"}}}}
		a.style.loaded = true
		a.style.cats = []netease.StyleCategory{{ID: 1000, Name: "曲风"}}
		if sc.playing[0] != "" {
			cover("playing", sc.playing)
			a.pl.Cue([]netease.Track{{ID: 900, Name: "在放的歌", Duration: 200000, Album: netease.Album{PicURL: "playing"}}})
		}
		tt := ui.NewTester(a.view, 1500, 760)
		tt.SetDark(sc.dark)
		tt.Advance(2 * time.Second)
		save := func(name string) {
			tt.Frame()
			f, err := os.Create(filepath.Join(dir, "deck-"+sc.name+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
		save("")
		if r, ok := tt.Find("第1首"); ok {
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			tt.Advance(800 * time.Millisecond)
			save("-hover")
		}
	}
}

// deckLookCover is a cover of from fading to to across.
func deckLookCover(from, to ui.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			c := from.Mix(to, float32(x+y)/126)
			img.Set(x, y, color.RGBA{c.R, c.G, c.B, 255})
		}
	}
	return img
}
