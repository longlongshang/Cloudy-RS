package app

import (
	"time"

	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A recorded key is written the way the system's shortcut registry reads it.
func TestShortcutFromEvent(t *testing.T) {
	cases := []struct {
		ev   ui.InputEvent
		want string
		ok   bool
	}{
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyP, Mods: ui.Ctrl | ui.Alt}, "Ctrl+Alt+P", true},
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyF5}, "F5", true},
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyRight, Mods: ui.Ctrl | ui.Shift}, "Ctrl+Shift+Right", true},
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyP, Mods: ui.Shift}, "", false},
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyP}, "", false},
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyUnknown, Mods: ui.Ctrl}, "", false},
		// The keypad's keys are their own (#93).
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.Key1, Mods: ui.Ctrl | ui.Alt}, "Ctrl+Alt+1", true},
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.Key1, Keypad: true, Mods: ui.Ctrl | ui.Alt}, "Ctrl+Alt+Num1", true},
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyEqual, Keypad: true, Mods: ui.Ctrl}, "Ctrl+NumAdd", true},
		{ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeySlash, Keypad: true, Mods: ui.Alt}, "Alt+NumDiv", true},
	}
	for _, c := range cases {
		got, ok := shortcutFromEvent(c.ev)
		if got != c.want || ok != c.ok {
			t.Errorf("%+v: got %q %v, want %q %v", c.ev, got, ok, c.want, c.ok)
		}
	}
}

// Recording an action saves its key and registers that key at once.
func TestShortcutEditorRecords(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.GlobalKeys = true
	oldRegister, oldUnregister := registerShortcut, unregisterShortcut
	var registered []string
	registerShortcut = func(acc string, fn func()) error {
		registered = append(registered, acc)
		return nil
	}
	unregisterShortcut = func(string) {}
	defer func() { registerShortcut, unregisterShortcut = oldRegister, oldUnregister }()
	a.applyGlobalKeys()
	a.keys.setup.recording = "play"
	if !a.recordShortcut(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyK, Mods: ui.Ctrl | ui.Alt}) {
		t.Fatal("the key was not taken")
	}
	if got := a.settings.Shortcuts["play"]; got != "Ctrl+Alt+K" {
		t.Fatalf("saved %q", got)
	}
	if got := a.keys.bound["play"]; got != "Ctrl+Alt+K" {
		t.Fatalf("registered %q, all %v", got, registered)
	}
	if a.keys.setup.recording != "" {
		t.Fatal("still recording")
	}
}

// A letter without a modifier is too easy to trigger by accident.
func TestShortcutRecordingRejectsALetterAlone(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.keys.setup.recording = "play"
	a.recordShortcut(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyP})
	if a.settings.Shortcuts["play"] != "" || a.keys.setup.err == "" {
		t.Fatalf("saved %q, err %q", a.settings.Shortcuts["play"], a.keys.setup.err)
	}
}

// A custom key already used by another action is refused, naming that action.
func TestShortcutRecordingRejectsDuplicate(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.Shortcuts = map[string]string{"play": "Ctrl+Alt+K"}
	a.keys.setup.recording = "next"
	a.recordShortcut(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyK, Mods: ui.Ctrl | ui.Alt})
	if a.settings.Shortcuts["next"] != "" || !strings.Contains(a.keys.setup.err, "播放/暂停") {
		t.Fatalf("saved %q, err %q", a.settings.Shortcuts["next"], a.keys.setup.err)
	}
	if a.keys.setup.recording != "next" {
		t.Fatal("the action stopped recording")
	}
}

// A key held by another app counts as taken rather than replacing its action.
func TestShortcutRegisterFailure(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.GlobalKeys = true
	oldRegister, oldUnregister := registerShortcut, unregisterShortcut
	registerShortcut = func(string, func()) error { return errors.New("taken") }
	unregisterShortcut = func(string) {}
	defer func() { registerShortcut, unregisterShortcut = oldRegister, oldUnregister }()
	a.applyGlobalKeys()
	keyed := 0
	for _, act := range shortcutActions {
		if len(act.keys) > 0 {
			keyed++
		}
	}
	// 再听一遍 has no key unless chosen: none held, none taken.
	if len(a.keys.taken) != keyed || a.keys.taken["again"] || len(a.keys.bound) != 0 {
		t.Fatalf("taken %v, keys %v", a.keys.taken, a.keys.bound)
	}
}

// Who holds the keys is told by who runs: another Cloudy first, which took
// the same defaults, then NetEase's player; Cloudy's own tools hold none.
func TestHolderOf(t *testing.T) {
	for _, c := range []struct {
		names []string
		want  string
	}{
		{[]string{"explorer.exe", "Cloudy.exe"}, "另一个 Cloudy"},
		{[]string{"cloudmusic.exe", "Cloudy Test.exe"}, "另一个 Cloudy"},
		{[]string{"cloudmusic.exe", "cloudy-dev-mcp.exe"}, "网易云音乐"},
		{[]string{"cloudy-dev-mcp.exe", "wpscloudsvr.exe"}, ""},
	} {
		if got := holderOf(c.names); got != c.want {
			t.Errorf("holderOf(%q) = %q, want %q", c.names, got, c.want)
		}
	}
}

// In the settings, a press on an action's keys records new ones, there in
// its row, and saves them (#529).
func TestShortcutRecordedInItsRow(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	oldRegister, oldUnregister := registerShortcut, unregisterShortcut
	registerShortcut = func(string, func()) error { return nil }
	unregisterShortcut = func(string) {}
	defer func() { registerShortcut, unregisterShortcut = oldRegister, oldUnregister }()
	a.applyGlobalKeys()
	a.openSettingsAt(settingsSystem)
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	if !tt.HasText("再听一遍") {
		t.Fatalf("rows %q", tt.Texts())
	}
	if err := tt.Click("播放/暂停的组合键"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.keys.setup.recording != "play" || !tt.HasText("按下组合键… Esc 取消") {
		t.Fatalf("not recording: %q", a.keys.setup.recording)
	}
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyK)
	tt.Frame()
	if got := a.settings.Shortcuts["play"]; got != "Ctrl+Alt+K" {
		t.Fatalf("saved %q", got)
	}
}

// With NM_FRAMES set, saves the shortcut rows at regular and compact sizes,
// another Cloudy holding some of the keys.
func TestShortcutRowsFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip()
	}
	for _, size := range []struct{ w, h int }{{1180, 780}, {880, 580}} {
		for _, dark := range []bool{false, true} {
			for _, off := range []bool{false, true} {
				a := newTestApp()
				a.settings = defaultSettings()
				a.settings.GlobalKeys = !off
				a.settings.Shortcuts = map[string]string{
					"play": "Ctrl+Alt+K",
					"mute": "Ctrl+Alt+Shift+X",
				}
				a.settings.Shortcuts["like"] = "off"
				a.keys.bound = map[string]string{
					"play": "Ctrl+Alt+K", "next": "Ctrl+Alt+Right",
					"prev": "Ctrl+Alt+Left", "desk": "Ctrl+Alt+Shift+D",
				}
				if !off {
					a.keys.taken = map[string]bool{"volume-up": true, "volume-down": true, "show": true}
					a.keys.holder = "另一个 Cloudy"
				}
				a.openSettingsAt(settingsSystem)
				tt := ui.NewTester(a.view, size.w, size.h)
				tt.SetDark(dark)
				tt.SetPreferences(ui.Preferences{ReduceMotion: true})
				tt.Frame()
				// Once what fades in has.
				tt.Advance(time.Second)
				tt.Frame()
				name := fmt.Sprintf("shortcuts-%d-%t-%t.png", size.w, dark, off)
				f, err := os.Create(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, tt.Image()); err != nil {
					t.Fatal(err)
				}
				f.Close()
			}
		}
	}
}

// While a key is recorded the global keys are let go, so the system does
// not run them in place of recording them, and come back after.
func TestShortcutRecordingPausesKeys(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.GlobalKeys = true
	oldRegister, oldUnregister := registerShortcut, unregisterShortcut
	held := map[string]bool{}
	registerShortcut = func(acc string, fn func()) error { held[acc] = true; return nil }
	unregisterShortcut = func(acc string) { delete(held, acc) }
	defer func() { registerShortcut, unregisterShortcut = oldRegister, oldUnregister }()
	a.applyGlobalKeys()
	if !held["Ctrl+Alt+Left"] {
		t.Fatal("Ctrl+Alt+Left is not registered")
	}
	a.pauseKeys(true)
	if len(held) != 0 {
		t.Fatalf("keys still held while recording: %v", held)
	}
	if a.keys.bound["prev"] != "Ctrl+Alt+Left" {
		t.Fatal("the keys shown were forgotten")
	}
	a.pauseKeys(false)
	if !held["Ctrl+Alt+Left"] {
		t.Fatal("the keys did not come back")
	}
}

// One shortcut turned off is not registered, not even its default, and
// the others still are; on again, it has its default back.
func TestShortcutTurnedOff(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.GlobalKeys = true
	oldRegister, oldUnregister := registerShortcut, unregisterShortcut
	registerShortcut = func(string, func()) error { return nil }
	unregisterShortcut = func(string) {}
	defer func() { registerShortcut, unregisterShortcut = oldRegister, oldUnregister }()
	a.applyGlobalKeys()
	var act shortcutAction
	for _, s := range shortcutActions {
		if len(s.keys) > 0 {
			act = s
			break
		}
	}
	a.setShortcutOff(act, true)
	if key := a.keys.bound[act.id]; key != "" {
		t.Fatalf("turned off, %s still has %s", act.id, key)
	}
	if len(a.keys.taken) != 0 {
		t.Fatalf("a shortcut turned off counts as taken by another app")
	}
	if got, _ := a.shortcutShown(act); got != act.keys[0] {
		t.Fatalf("turned off, its row shows %q, not the key it will have", got)
	}
	if len(a.keys.bound) == 0 {
		t.Fatal("the other shortcuts went with it")
	}
	a.setShortcutOff(act, false)
	if key := a.keys.bound[act.id]; key != act.keys[0] {
		t.Fatalf("on again, %s has %q, not its default", act.id, key)
	}
	// One chosen is kept while it is off, and back on again.
	a.settings.Shortcuts[act.id] = "Ctrl+Alt+K"
	a.setShortcutOff(act, true)
	if got := a.settings.Shortcuts[act.id]; got != "off:Ctrl+Alt+K" {
		t.Fatalf("turned off, saved %q", got)
	}
	if a.keys.bound[act.id] != "" {
		t.Fatal("turned off, its key is still held")
	}
	a.setShortcutOff(act, false)
	if key := a.keys.bound[act.id]; key != "Ctrl+Alt+K" {
		t.Fatalf("on again, %s has %q, not the key chosen", act.id, key)
	}
}

// The keypad's keys show as 小键盘 and what they type, a cap each.
func TestKeyLabelKeypad(t *testing.T) {
	for acc, want := range map[string]string{
		"Ctrl+Alt+Num1": "Ctrl+Alt+小键盘1",
		"Ctrl+NumAdd":   "Ctrl+小键盘＋",
		"Alt+NumDec":    "Alt+小键盘.",
		"Ctrl+Alt+1":    "Ctrl+Alt+1",
		"Ctrl+Left":     "Ctrl+←",
	} {
		if got := keyLabel(acc); got != want {
			t.Errorf("keyLabel(%q) = %q, want %q", acc, got, want)
		}
	}
}
