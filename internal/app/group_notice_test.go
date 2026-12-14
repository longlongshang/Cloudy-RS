package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// After an update, the QQ group is told of once, in a dialog of its own
// that waits for what the update brought to be put away; a first install,
// and every launch after, says nothing of it.
func TestGroupNotice(t *testing.T) {
	real := fetchReleaseNotes
	fetchReleaseNotes = func(context.Context, string) (string, error) { return "- 新功能", nil }
	defer func() { fetchReleaseNotes = real }()
	var copied string
	was := copyText
	copyText = func(s string) error { copied = s; return nil }
	defer func() { copyText = was }()

	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.path = filepath.Join(t.TempDir(), "settings.json")
	a.noteVersion("1.5.0")
	if a.groupNotice.due || a.settings.GroupNoticed {
		t.Fatal("a first install is told of the group")
	}

	a = newTestApp()
	a.settings = defaultSettings()
	a.settings.path = filepath.Join(t.TempDir(), "settings.json")
	a.settings.LastVersion = "1.5.0"
	a.noteVersion("1.5.1")
	if !a.groupNotice.due || !loadSettingsFrom(a.settings.path).GroupNoticed {
		t.Fatal("the update does not make the group's dialog due, or it is not kept")
	}
	tt := ui.NewTester(a.view, 1100, 800)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if a.groupNotice.open || tt.HasText("Cloudy 有交流群了") {
		t.Fatal("the group's dialog opens over what the update brought")
	}
	if err := tt.Click("知道了"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if !a.groupNotice.open || !tt.HasText(qqGroup) {
		t.Fatal("the group's dialog does not open once the other is gone")
	}
	if err := tt.Click("复制群号"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if copied != qqGroup || !tt.HasText("已复制") {
		t.Fatalf("copied %q", copied)
	}
	if err := tt.Click("以后再说"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if a.groupNotice.open {
		t.Fatal("以后再说 does not close it")
	}

	a.settings.LastVersion = "1.5.1"
	a.noteVersion("1.5.2")
	if a.groupNotice.due {
		t.Fatal("told of the group again at the next update")
	}
}
