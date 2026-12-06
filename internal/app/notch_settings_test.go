package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The notch player, turned on from its greeting, is turned off in the
// settings (#375): its rows are under 快捷键与窗口 where there is a notch
// player, and nowhere else.
func TestNotchSettingsTurnItOff(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settingsView.tab = settingsSystem
	tt := ui.NewTester(a.settingsBody, 640, 3000)
	tt.Frame()
	if tt.HasText("显示刘海播放器") {
		t.Fatal("notch rows without a notch player")
	}

	a.notch = &notch{a: a} // no window, as in tests
	a.settings.Notch = true
	tt.Frame()
	for _, s := range []string{"刘海播放器", "显示刘海播放器", "播放时显示封面和波形", "在没有刘海的屏幕上常驻"} {
		if !tt.HasText(s) {
			t.Errorf("no %s", s)
		}
	}
	if err := clickSwitch(tt, "播放时显示封面和波形"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.NotchActivity {
		t.Error("the levels stayed on")
	}
	if err := clickSwitch(tt, "显示刘海播放器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.Notch {
		t.Fatal("the notch player stayed on")
	}
	if tt.HasText("播放时显示封面和波形") || tt.HasText("在没有刘海的屏幕上常驻") {
		t.Error("its sub-rows stayed with it off")
	}
	if err := clickSwitch(tt, "显示刘海播放器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settings.Notch {
		t.Error("did not turn on again")
	}

	// Listeners call it the Dynamic Island: a search by that name finds it.
	a.settingsView.query = "灵动岛"
	tt.Frame()
	if !tt.HasText("显示刘海播放器") {
		t.Error("a search for 灵动岛 does not find it")
	}
}

// With NM_FRAMES set, saves the page with the notch rows, light and dark,
// on and off.
func TestNotchSettingsFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("NM_FRAMES not set")
	}
	os.MkdirAll(dir, 0o755)
	for _, dark := range []bool{false, true} {
		for _, on := range []bool{true, false} {
			a := newTestApp()
			a.settings = defaultSettings()
			a.settings.Notch = on
			a.notch = &notch{a: a}
			a.settingsView.open = true
			a.settingsView.tab = settingsSystem
			view := func(c *ui.Context) {
				a.pal = paletteFor(c.Theme())
				a.settingsPanel(c)
			}
			tt := ui.NewTester(view, 900, 1000)
			tt.SetDark(dark)
			for range 20 {
				tt.Frame()
			}
			name := "notch-settings"
			if dark {
				name += "-dark"
			}
			if !on {
				name += "-off"
			}
			f, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			png.Encode(f, tt.Image())
			f.Close()
			if on && !dark {
				a.settingsView.query = "灵动岛"
				for range 20 {
					tt.Frame()
				}
				f, _ := os.Create(filepath.Join(dir, "notch-settings-search.png"))
				png.Encode(f, tt.Image())
				f.Close()
			}
		}
	}
}

// clickSwitch clicks the switch at the end of the row named label, in a
// tester 640 wide, where it is about x 570: the label takes no click.
func clickSwitch(tt *ui.Tester, label string) error {
	r, ok := tt.Find(label)
	if !ok {
		return fmt.Errorf("no row %q", label)
	}
	tt.ClickAt(570, r.Y+r.H/2)
	return nil
}
