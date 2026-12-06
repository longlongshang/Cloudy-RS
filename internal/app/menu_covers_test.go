package app

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
)

// With NM_FRAMES set, saves 添加到歌单 of a song's menu, its playlists with
// their covers, in the light and the dark, with glass and without.
func TestMenuCoverFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("set NM_FRAMES to a directory to save frames")
	}
	art := t.TempDir()
	cover := func(name string, a, b color.RGBA) string {
		img := image.NewRGBA(image.Rect(0, 0, 192, 192))
		for y := range 192 {
			for x := range 192 {
				k := float64(x+y) / 382
				img.Set(x, y, color.RGBA{uint8(float64(a.R)*(1-k) + float64(b.R)*k), uint8(float64(a.G)*(1-k) + float64(b.G)*k), uint8(float64(a.B)*(1-k) + float64(b.B)*k), 255})
			}
		}
		path := filepath.Join(art, name+".png")
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		return path
	}
	mine := []netease.Playlist{
		{ID: 5, Name: "小明喜欢的音乐", SpecialType: 5},
		{ID: 10, Name: "通勤"},
		{ID: 11, Name: "peaceful familiar melody", CoverURL: cover("a", color.RGBA{250, 196, 120, 255}, color.RGBA{230, 90, 110, 255})},
		{ID: 12, Name: "peaceful familiar melody", CoverURL: cover("b", color.RGBA{90, 170, 240, 255}, color.RGBA{60, 60, 160, 255})},
		{ID: 13, Name: "lyrics", CoverURL: cover("c", color.RGBA{120, 220, 170, 255}, color.RGBA{30, 120, 110, 255})},
		{ID: 14, Name: "一个名字很长很长的歌单，看看它在菜单里怎么收尾", CoverURL: cover("d", color.RGBA{200, 160, 250, 255}, color.RGBA{110, 70, 190, 255})},
		{ID: 15, Name: "还没有封面的歌单"},
	}
	for _, glass := range []bool{true, false} {
		for _, dark := range []bool{false, true} {
			name := "light"
			if dark {
				name = "dark"
			}
			if !glass {
				name += "-plain"
			}
			a := editTestApp()
			posts := make(chan func(), 64)
			a.art = newArtCache(func(f func()) { posts <- f })
			a.mine = mine
			a.mineCollapsed = true
			a.settings.GlassPanels = glass
			tt := ui.NewTester(a.view, 1200, 800)
			tt.SetDark(dark)
			tt.Frame()
			if err := tt.RightClick("宝船"); err != nil {
				t.Fatal(err)
			}
			if err := chooseItem(tt, "添加到歌单"); err != nil {
				t.Fatal(err)
			}
			for range 30 {
				time.Sleep(30 * time.Millisecond)
				for len(posts) > 0 {
					(<-posts)()
				}
				tt.Advance(100 * time.Millisecond)
				tt.Frame()
			}
			// Under the pointer, the second of the two of one name.
			if r, ok := tt.Find("peaceful familiar melody"); ok {
				tt.Move(r.X+r.W/2, r.Y+r.H/2+39)
				tt.Advance(300 * time.Millisecond)
				tt.Frame()
			}
			shot(t, filepath.Join(dir, "menu-covers-"+name+".png"), tt)
		}
	}
	// The player bar's, with many: it searches, and scrolls.
	many := slices.Clone(mine)
	for i := range 12 {
		pl := netease.Playlist{ID: int64(20 + i), Name: fmt.Sprintf("歌单 %d", i+1)}
		if i%3 != 2 {
			pl.CoverURL = cover(fmt.Sprint("m", i), color.RGBA{uint8(60 + 15*i), 140, uint8(220 - 12*i), 255}, color.RGBA{40, uint8(40 + 10*i), 90, 255})
		}
		many = append(many, pl)
	}
	for _, dark := range []bool{false, true} {
		a := playerBarLayoutApp()
		posts := make(chan func(), 64)
		a.art = newArtCache(func(f func()) { posts <- f })
		a.profile = &netease.Profile{UserID: 1, Nickname: "小明"}
		a.mine = many
		tt := playerBarTester(a, 1200)
		tt.SetDark(dark)
		add := barElement(t, tt, "添加到歌单")
		tt.ClickAt(add.X+add.W/2, add.Y+add.H/2)
		for range 30 {
			time.Sleep(30 * time.Millisecond)
			for len(posts) > 0 {
				(<-posts)()
			}
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		name := "light"
		if dark {
			name = "dark"
		}
		shot(t, filepath.Join(dir, "menu-covers-bar-"+name+".png"), tt)
	}
}

// shot saves what tt shows at path.
func shot(t *testing.T, path string, tt *ui.Tester) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// The listener's playlists show their covers in 添加到歌单, a cover's place
// for one with none, and the menu's other rows keep as wide a room for
// their icons, for all the names to start in one line.
func TestAddToPlaylistShowsCovers(t *testing.T) {
	a := editTestApp()
	a.mine[2].CoverURL = "https://p1.music.126.net/sleep.jpg"
	tr := &netease.Track{ID: 2, Name: "宝船"}
	acts := a.playlistActions(tr, 10)
	sub := acts[0].sub
	var rows []menuAction
	for _, g := range sub {
		rows = append(rows, g...)
	}
	for _, r := range rows {
		if r.label == "新建歌单…" {
			if r.pictured {
				t.Error("新建歌单… shows a cover")
			}
			continue
		}
		if !r.pictured {
			t.Errorf("%s shows no cover", r.label)
		}
		if r.label == "睡前" && r.cover != "https://p1.music.126.net/sleep.jpg" {
			t.Errorf("睡前's cover %q", r.cover)
		}
	}
	if got := menuSlot(sub); got != menuCover {
		t.Errorf("room for icons %v, want %v", got, menuCover)
	}
	if got := menuSlot([][]menuAction{{{label: "复制", icon: iconCopy}}}); got != menuIcon {
		t.Errorf("a menu of icons has room %v, want %v", got, menuIcon)
	}
}
