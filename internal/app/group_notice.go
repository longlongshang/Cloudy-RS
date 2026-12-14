package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// groupNoticeState is the dialog that tells of the listeners' QQ group,
// once, at the first launch after an update: after what the update brought
// and the channel to choose are put away, for one dialog at a time.
type groupNoticeState struct {
	due    bool      // it is to open, once the others are gone
	open   bool      // it is open
	clear  time.Time // since when no other dialog of the launch is open
	copied time.Time // when its number was copied
}

// groupNoticeWait is how long the dialog waits after the one before it
// went, for the two not to cross.
const groupNoticeWait = 600 * time.Millisecond

// noteGroup makes the dialog of the QQ group due, if it was never shown.
func (a *app) noteGroup() {
	s := &a.settings
	if s.GroupNoticed {
		return
	}
	s.GroupNoticed = true
	s.save()
	a.groupNotice.due = true
}

// groupNoticeDialog is that dialog: the group's number, large, to copy.
func (a *app) groupNoticeDialog(c *ui.Context) {
	g := &a.groupNotice
	if g.due {
		now := c.Now()
		busy := a.whatsNew.open || a.whatsNew.held || a.channel.asking || a.update.open
		switch {
		case busy:
			g.clear = time.Time{}
		case g.clear.IsZero():
			g.clear = now
			time.AfterFunc(groupNoticeWait, func() { a.post(func() {}) })
		case now.Sub(g.clear) >= groupNoticeWait:
			g.due, g.open = false, true
		}
	}
	p, ink := a.pal, a.inkOn(false)
	a.dialog(c, "group-notice", 0.35, &g.open, func(panel ui.Element) {
		a.dialogPane(panel, 26, false)
		panel.Width(420).TextColor(ink.text).Label("Cloudy 交流群")
		dialogHeader(c, ink, "Cloudy 有交流群了", "", func() { g.open = false })
		ui.Column(c).Padding(0, 28).Gap(14).Children(func() {
			ui.Text(c, "聊使用、问题和新功能，新版本也会第一时间在群里说。").FontSize(13.5).LineHeight(1.6).TextColor(ink.text)
			ui.Column(c).Padding(16, 18).Gap(4).Radius(14).Background(p.accent.Alpha(0.1)).Children(func() {
				ui.Text(c, "QQ 群号").FontSize(12.5).TextColor(ink.muted)
				ui.Text(c, qqGroup).FontSize(28).FontWeight(700).FontFeatures("tnum").TextColor(p.accent).Selectable().SelectionColor(p.accent.Alpha(0.32))
			})
			ui.Text(c, "以后也可以在「设置 › 关于 › 交流与反馈」里找到群号。").FontSize(12.5).LineHeight(1.5).TextColor(ink.muted)
		})
		dialogFooter(c, func() {
			if settingButton(c.Key("later"), ink, "以后再说", nil, false, false).Clicked() {
				g.open = false
			}
			label := "复制群号"
			if !g.copied.IsZero() && c.Now().Sub(g.copied) < copiedFor {
				label = "已复制"
			}
			if primaryButton(c.Key("copy"), label, iconCopy, p, false).Clicked() && copyText(qqGroup) == nil {
				g.copied = c.Now()
				time.AfterFunc(copiedFor, func() { a.post(func() {}) })
			}
		})
	})
}
