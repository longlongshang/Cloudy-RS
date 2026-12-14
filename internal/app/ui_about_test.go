package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 关于 gives the QQ group's number to copy, and keeps the message to write
// closed under its row until it is opened.
func TestAboutTalk(t *testing.T) {
	var copied string
	was := copyText
	defer func() { copyText = was }()
	copyText = func(s string) error { copied = s; return nil }
	a := newTestApp()
	a.settings = defaultSettings()
	a.settingsView.open, a.settingsView.tab = true, settingsAbout
	tt := ui.NewTester(a.view, 1100, 900)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	pane, _ := tt.Find("关于设置项")
	tt.Scroll(pane.X+40, pane.Y+pane.H/2, 0, 600)
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText(qqGroup) || !tt.HasText("问题和建议") || !tt.HasText("诊断日志") {
		t.Fatal("交流与反馈 is not shown whole")
	}
	if tt.HasText("去 GitHub 反馈") {
		t.Fatal("the message is open before it was asked for")
	}
	if err := tt.Click("复制"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if copied != qqGroup || !tt.HasText("已复制") {
		t.Fatalf("copied %q", copied)
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if tt.HasText("已复制") {
		t.Fatal("已复制 stays")
	}
	if err := tt.Click("写反馈"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if !a.feedback.open || !tt.HasText("去 GitHub 反馈") {
		t.Fatal("the message does not open")
	}
}
