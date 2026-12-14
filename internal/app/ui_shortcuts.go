package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// The global keys in the settings (#529): each action in a row of its own
// in the 快捷键 group of 快捷键与窗口, its keys shown as keycaps. A press
// on them records new ones, there in the row; its ⌄ records or puts the
// default back, and its switch turns it off. An action whose keys another
// app holds has a ⊘ beside its name, at the same place in every row.

// shortcutEditor is a key being recorded: for which action, since when, the
// field the keys pressed go to, and what went wrong, said in the row of
// errFor.
type shortcutEditor struct {
	recording string
	since     time.Time
	capture   ui.Handle
	focus     bool // the field is to take the keys, on its next build
	err       string
	errFor    string
}

// shortcutOff is the key of an action the listener turned off, one by one
// (a viewer, 1.3.1): it then has none, not even its default. "off:" and a
// key is one turned off that had that key, which on again it has back.
const shortcutOff = "off"

// shortcutNameWidth is how wide the name of an action is in its row, the
// longest included: the ⊘ after it stands in one line down the group.
const shortcutNameWidth = 140

// iconInUse marks a key another app holds.
var iconInUse = strokeIcon(`<circle cx="12" cy="12" r="8.5"/><path d="m6 6 12 12"/>`)

// shortcutShown is the key act has, as its row shows it: the one chosen,
// else the one registered, else its first default; "" for none. held is
// whether another app holds it, all of its defaults for a default.
func (a *app) shortcutShown(act shortcutAction) (key string, held bool) {
	custom, _ := a.shortcutSetting(act.id)
	held = a.keys.taken[act.id]
	switch {
	case custom != "":
		return custom, held
	case a.keys.bound[act.id] != "":
		return a.keys.bound[act.id], false
	case len(act.keys) > 0:
		return act.keys[0], held
	}
	return "", false
}

// keysHolder says who holds the keys Cloudy could not register, ready for
// what follows: "另一个 Cloudy " with its space before the Chinese.
func (a *app) keysHolder() string {
	return holderWords(a.keys.holder)
}

// holderWords is who, "" for unknown, as the start of a sentence.
func holderWords(who string) string {
	if who == "" {
		return "其他软件"
	}
	if last := who[len(who)-1]; last < 0x80 {
		return who + " "
	}
	return who
}

// holderColor is the color a key held is marked in: the caution's, where
// Cloudy knows who has it; muted, where it can only say 其他软件.
func (a *app) holderColor(ink paneInk) ui.Color {
	if a.keys.holder != "" {
		return warnColor
	}
	return ink.muted
}

// shortcutsGroup is the 快捷键 group: the switch of all the global keys,
// then each action, then putting all back as they were.
func (a *app) shortcutsGroup(k *settingsKit) {
	s := &a.settings
	k.group("快捷键", func() {
		k.row("全局快捷键", "在其他软件里也能用", func() {
			if n := len(a.keys.taken); s.GlobalKeys && n > 0 {
				color := a.holderColor(k.ink)
				ui.Row(k.c).Gap(5).AlignItems(ui.Center).Shrink(1).MinWidth(0).Margin(0, 6, 0, 0).Children(func() {
					ui.Icon(k.c, iconInUse).Size(15, 15).Shrink(0).TextColor(color)
					ui.Text(k.c, fmt.Sprintf("%s正在用其中 %d 个", a.keysHolder(), n)).FontSize(14).TextColor(color).SingleLine().Shrink(1).MinWidth(0)
				})
			}
			k.toggle("global-keys", "全局快捷键", &s.GlobalKeys, false, a.applyGlobalKeys)
		})
		for _, act := range shortcutActions {
			a.shortcutRow(k, act)
		}
		k.row("恢复默认快捷键", "自己录的组合键和禁用的都会清掉", func() {
			k.confirm("shortcut-reset", "恢复", false, func() {
				a.settings.Shortcuts = nil
				a.settings.save()
				a.applyGlobalKeys()
				a.keys.setup.recording, a.keys.setup.err = "", ""
				a.toast = "已恢复默认快捷键"
				a.redraw()
			})
		})
		if k.probe {
			return
		}
		// What the keys pressed while a row records go to: out of the way,
		// taking no room.
		st := &a.keys.setup
		capture := ui.Box(k.c.Key("shortcut-capture")).Absolute().Size(1, 1).Focusable().Bind(&st.capture)
		capture.HandleInput(func(ev ui.InputEvent) bool { return a.recordShortcut(ev) })
		if st.focus {
			st.focus = false
			st.capture.Focus(k.c)
		}
	})
}

// shortcutRow is act's row: its name, a ⊘ if another app holds its key, its
// key, its ⌄ and its switch.
func (a *app) shortcutRow(k *settingsKit, act shortcutAction) {
	if !k.match(act.label) {
		return
	}
	if k.probe {
		k.hits++
		return
	}
	c, ink := k.c, k.ink
	first := k.rows == 0
	k.rows++
	line := ink.line.Alpha(0.75)
	st := &a.keys.setup
	key, held := a.shortcutShown(act)
	_, off := a.shortcutSetting(act.id)
	global := a.settings.GlobalKeys
	held = held && global && !off
	recording := st.recording == act.id
	dim := float32(1)
	if off || !global {
		dim = 0.5
	}
	ui.Row(c.Key("shortcut-row-"+act.id)).Padding(4, 12, 4, 16).Gap(10).AlignItems(ui.Center).MinHeight(48).
		Draw(func(p *ui.Painter, b ui.Rect) {
			if !first {
				p.Fill(ui.Rect{X: b.X + 16, Y: b.Y, W: b.W - 16, H: 1}, line, 0)
			}
		}).
		Children(func() {
			ui.Text(c, act.label).FontSize(14).Width(shortcutNameWidth).Shrink(0).SingleLine().Opacity(dim)
			ui.Box(c).Size(28, 20).Shrink(0).AlignItems(ui.Center).Children(func() {
				if held {
					why := a.keysHolder() + "正在用这个组合键，点它换一个"
					ui.Box(c.Key("in-use-"+act.id)).Size(20, 20).Center().Tooltip(why).Label(why).Children(func() {
						ui.Icon(c, iconInUse).Size(16, 16).TextColor(a.holderColor(ink))
					})
				}
			})
			ui.Spacer(c)
			if st.errFor == act.id && st.err != "" {
				ui.Text(c, st.err).FontSize(12.5).TextColor(warnColor).SingleLine().Shrink(1).MinWidth(0)
			}
			b := ui.ButtonBase(c.Key("keys-" + act.id)).Height(32).PaddingX(6).Gap(4).Radius(8).AlignItems(ui.Center).Shrink(0).
				FocusRing(false).Label(act.label + "的组合键").Tooltip("点击录制新的组合键")
			bg := ui.Transparent
			if b.Hovered() || recording {
				bg = ink.hover
			}
			b.Background(b.AnimateColor("bg", bg, motionHover))
			if recording {
				b.Border(1.5, a.pal.accent)
			}
			b.Children(func() {
				switch {
				case recording:
					ui.Text(c, "按下组合键… Esc 取消").FontSize(12.5).FontWeight(600).TextColor(a.pal.accent).SingleLine().Margin(0, 4, 0, 4)
				case key == "":
					ui.Text(c, "未设置").FontSize(12.5).TextColor(ink.faint).Margin(0, 4, 0, 4)
				default:
					caps := dim
					if held {
						caps = 0.45
					}
					ui.Row(c).Gap(4).AlignItems(ui.Center).Opacity(caps).Children(func() { keycaps(c, keyLabel(key), ink) })
				}
			})
			if b.Clicked() {
				if recording {
					st.recording, st.err = "", ""
				} else {
					a.recordFor(act.id)
				}
				a.redraw()
			}
			more := ui.ButtonBase(c.Key("more-"+act.id)).Size(26, 32).Radius(8).Center().Shrink(0).FocusRing(false).Label(act.label + "的更多选项")
			mbg := ui.Transparent
			if more.Hovered() {
				mbg = ink.hover
			}
			more.Background(more.AnimateColor("bg", mbg, motionHover)).Children(func() {
				ui.Icon(c, iconDown).Size(12, 12).TextColor(ink.faint)
			})
			if more.Clicked() {
				a.menuBelow(more, false, a.shortcutMenu(act, held), nil)
			}
			on := !off
			// Off with all of them, it shows so, and may still be set.
			sw := settingSwitch(c.Key("on-"+act.id), &on).Label("启用" + act.label + "的快捷键")
			if !global {
				sw.Opacity(0.5)
			}
			if sw.Changed() {
				a.setShortcutOff(act, !on)
			}
		})
}

// shortcutMenu is what act's ⌄ opens: who holds its key, if another app
// does, then recording a new one and its default back.
func (a *app) shortcutMenu(act shortcutAction, held bool) [][]menuAction {
	var groups [][]menuAction
	if held {
		who := a.keysHolder() + "正在用"
		groups = append(groups, []menuAction{{label: who, icon: iconInUse, locked: who + "这个组合键，录一个别的吧"}})
	}
	acts := []menuAction{{label: "录制新组合键", icon: iconKeyboard, do: func() { a.recordFor(act.id) }}}
	if len(act.keys) > 0 {
		acts = append(acts, menuAction{label: "恢复默认", note: keyLabel(act.keys[0]), icon: iconReload, do: func() { a.resetShortcut(act) }})
	}
	return append(groups, acts)
}

// recordFor starts recording a key for action id.
func (a *app) recordFor(id string) {
	st := &a.keys.setup
	st.recording, st.since, st.focus = id, time.Now(), true
	st.err, st.errFor = "", ""
	a.redraw()
}

// shortcutRecording ends a recording whose row is gone, or whose field the
// keys no longer go to, a press elsewhere having taken them; and lets the
// global keys go while one goes on, so that the system does not run them in
// place of recording them.
func (a *app) shortcutRecording(c *ui.Context) {
	st := &a.keys.setup
	if st.recording != "" {
		away := !st.focus && !st.capture.Focused(c) && time.Since(st.since) > 300*time.Millisecond
		if !a.settingsView.open || away {
			st.recording = ""
		}
	}
	a.pauseKeys(st.recording != "")
}

// keycaps shows a combination as keys, each on a cap of its own: Ctrl,
// Alt, then the key.
func keycaps(c *ui.Context, keys string, ink paneInk) {
	for i, key := range strings.Split(keys, "+") {
		ui.Box(c.Key(i)).Height(24).MinWidth(24).PaddingX(7).Radius(8).Center().
			Background(ink.hover).Border(0.5, ink.line).Shadow(0, 1, 0, 0, ink.line).Children(func() {
			ui.Text(c, strings.TrimSpace(key)).FontSize(11.5).FontWeight(600).FontFeatures("tnum").SingleLine()
		})
	}
}

// recordShortcut takes the keys pressed while a row records. What is wrong
// with them is said in the row, which goes on recording.
func (a *app) recordShortcut(ev ui.InputEvent) bool {
	st := &a.keys.setup
	if st.recording == "" || ev.Kind != ui.InputKeyDown {
		return false
	}
	if ev.Repeat {
		return true
	}
	if ev.Key == ui.KeyEscape {
		st.recording, st.err = "", ""
		a.redraw()
		return true
	}
	var act shortcutAction
	for _, candidate := range shortcutActions {
		if candidate.id == st.recording {
			act = candidate
			break
		}
	}
	wrong := func(why string) bool {
		st.err, st.errFor = why, act.id
		a.redraw()
		return true
	}
	keys, ok := shortcutFromEvent(ev)
	if !ok {
		return wrong("要按 Ctrl/Alt 加一个键，或 F1–F12")
	}
	for _, other := range shortcutActions {
		if other.id == act.id {
			continue
		}
		if _, off := a.shortcutSetting(other.id); off {
			continue
		}
		if used, _ := a.shortcutShown(other); used != "" && strings.EqualFold(used, keys) {
			return wrong("已用于「" + other.label + "」")
		}
	}
	// Held by another app (NetEase's own player holds Ctrl+Alt+M), it would
	// not work: the listener learns it now, not after saving.
	if a.settings.GlobalKeys && !strings.EqualFold(a.keys.bound[act.id], keys) {
		if err := registerShortcut(keys, func() {}); err != nil {
			return wrong(holderWords(keyHolder()) + "正在用，换一个")
		}
		unregisterShortcut(keys)
	}
	if a.settings.Shortcuts == nil {
		a.settings.Shortcuts = map[string]string{}
	}
	// Recorded, it is on.
	a.settings.Shortcuts[act.id] = keys
	a.settings.save()
	a.applyGlobalKeys()
	st.recording, st.err = "", ""
	if !a.settings.GlobalKeys {
		a.toast = "已保存；打开全局快捷键后生效"
	}
	a.redraw()
	return true
}

var shortcutKeyNames = map[ui.Key]string{
	ui.KeySpace: "Space", ui.KeyEnter: "Enter", ui.KeyTab: "Tab", ui.KeyBackspace: "Backspace",
	ui.KeyDelete: "Delete", ui.KeyInsert: "Insert", ui.KeyHome: "Home", ui.KeyEnd: "End",
	ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown", ui.KeyLeft: "Left", ui.KeyRight: "Right",
	ui.KeyUp: "Up", ui.KeyDown: "Down",
	ui.KeyMinus: "-", ui.KeyEqual: "=", ui.KeyComma: ",", ui.KeyPeriod: ".",
	ui.KeySlash: "/", ui.KeySemicolon: ";", ui.KeyQuote: "'", ui.KeyBracketLeft: "[",
	ui.KeyBracketRight: "]", ui.KeyBackslash: "\\", ui.KeyBackquote: "`",
	ui.Key0: "0", ui.Key1: "1", ui.Key2: "2", ui.Key3: "3", ui.Key4: "4",
	ui.Key5: "5", ui.Key6: "6", ui.Key7: "7", ui.Key8: "8", ui.Key9: "9",
	ui.KeyA: "A", ui.KeyB: "B", ui.KeyC: "C", ui.KeyD: "D", ui.KeyE: "E",
	ui.KeyF: "F", ui.KeyG: "G", ui.KeyH: "H", ui.KeyI: "I", ui.KeyJ: "J",
	ui.KeyK: "K", ui.KeyL: "L", ui.KeyM: "M", ui.KeyN: "N", ui.KeyO: "O",
	ui.KeyP: "P", ui.KeyQ: "Q", ui.KeyR: "R", ui.KeyS: "S", ui.KeyT: "T",
	ui.KeyU: "U", ui.KeyV: "V", ui.KeyW: "W", ui.KeyX: "X", ui.KeyY: "Y", ui.KeyZ: "Z",
	ui.KeyF1: "F1", ui.KeyF2: "F2", ui.KeyF3: "F3", ui.KeyF4: "F4",
	ui.KeyF5: "F5", ui.KeyF6: "F6", ui.KeyF7: "F7", ui.KeyF8: "F8",
	ui.KeyF9: "F9", ui.KeyF10: "F10", ui.KeyF11: "F11", ui.KeyF12: "F12",
}

// keypadKeyNames name the keypad's keys as accelerators do: the system
// tells them from the keys they type the same as (#93).
var keypadKeyNames = map[ui.Key]string{
	ui.Key0: "Num0", ui.Key1: "Num1", ui.Key2: "Num2", ui.Key3: "Num3", ui.Key4: "Num4",
	ui.Key5: "Num5", ui.Key6: "Num6", ui.Key7: "Num7", ui.Key8: "Num8", ui.Key9: "Num9",
	ui.KeyEqual: "NumAdd", ui.KeyMinus: "NumSub", ui.KeyPeriod: "NumDec", ui.KeySlash: "NumDiv",
}

func shortcutFromEvent(ev ui.InputEvent) (string, bool) {
	name := shortcutKeyNames[ev.Key]
	if n := keypadKeyNames[ev.Key]; ev.Keypad && n != "" {
		name = n
	}
	if name == "" {
		return "", false
	}
	var mods []string
	if ev.Mods&ui.Ctrl != 0 {
		mods = append(mods, "Ctrl")
	}
	if ev.Mods&ui.Alt != 0 {
		mods = append(mods, "Alt")
	}
	if ev.Mods&ui.Shift != 0 {
		mods = append(mods, "Shift")
	}
	if ev.Mods&ui.Super != 0 {
		mods = append(mods, "Super")
	}
	strong := ev.Mods&(ui.Ctrl|ui.Alt|ui.Super) != 0
	function := ev.Key >= ui.KeyF1 && ev.Key <= ui.KeyF12
	if !strong && !function {
		return "", false
	}
	if len(mods) == 0 {
		return name, true
	}
	return strings.Join(mods, "+") + "+" + name, true
}

// keypadLabels show the keypad's keys that are not digits.
// The plus is the full-width one: keycaps splits a combination at "+".
var keypadLabels = map[string]string{"NumAdd": "＋", "NumSub": "-", "NumMult": "*", "NumDiv": "/", "NumDec": "."}

// keyLabel shows a combination as the settings and menus write keys: the
// arrows as arrows, the keypad's keys as 小键盘 and what they type, the
// rest as they are named.
func keyLabel(acc string) string {
	parts := strings.Split(acc, "+")
	for i, p := range parts {
		if l := keypadLabels[p]; l != "" {
			parts[i] = "小键盘" + l
			continue
		}
		if len(p) == 4 && strings.HasPrefix(p, "Num") && p[3] >= '0' && p[3] <= '9' {
			parts[i] = "小键盘" + p[3:]
			continue
		}
		switch p {
		case "Left":
			parts[i] = "←"
		case "Right":
			parts[i] = "→"
		case "Up":
			parts[i] = "↑"
		case "Down":
			parts[i] = "↓"
		}
	}
	return strings.Join(parts, "+")
}

// setShortcutOff turns act's key off, or back on with the key it had: the
// one chosen, else its default.
func (a *app) setShortcutOff(act shortcutAction, off bool) {
	custom, _ := a.shortcutSetting(act.id)
	if a.settings.Shortcuts == nil {
		a.settings.Shortcuts = map[string]string{}
	}
	switch {
	case off && custom != "":
		a.settings.Shortcuts[act.id] = shortcutOff + ":" + custom
	case off:
		a.settings.Shortcuts[act.id] = shortcutOff
	case custom != "":
		a.settings.Shortcuts[act.id] = custom
	default:
		delete(a.settings.Shortcuts, act.id)
	}
	a.settings.save()
	a.applyGlobalKeys()
	if a.keys.setup.errFor == act.id {
		a.keys.setup.err = ""
	}
	a.redraw()
}

// resetShortcut gives act its default keys back, on.
func (a *app) resetShortcut(act shortcutAction) {
	delete(a.settings.Shortcuts, act.id)
	a.settings.save()
	a.applyGlobalKeys()
	if a.keys.setup.errFor == act.id {
		a.keys.setup.err = ""
	}
	a.redraw()
}
