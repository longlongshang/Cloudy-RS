package app

import (
	"time"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/netease"
)

// qqGroup is the listeners' QQ group.
const qqGroup = "573579446"

// copiedFor is how long 复制 says 已复制 after a copy.
const copiedFor = 1600 * time.Millisecond

// talkGroup is where to talk with the author and other listeners: the QQ
// group, a message about a problem or an idea, which opens under its row,
// and the logs to send with one.
func (a *app) talkGroup(k *settingsKit) {
	f := &a.feedback
	k.group("交流与反馈", func() {
		k.rowOf(settingRow{label: "QQ 交流群", desc: qqGroup, keep: true, tip: "聊使用、问题和新功能的群"}, func() {
			label := "复制"
			if !f.copied.IsZero() && k.c.Now().Sub(f.copied) < copiedFor {
				label = "已复制"
			}
			if k.button("qq-copy", label, nil, false, false).Clicked() && copyText(qqGroup) == nil {
				f.copied = k.c.Now()
				time.AfterFunc(copiedFor, func() { a.post(func() {}) })
			}
		})
		open := f.open
		label := "写反馈"
		if open {
			label = "收起反馈"
		}
		k.opens("feedback-open", label, "问题和建议", "去 GitHub 反馈会带上软件和系统版本；没有 GitHub 账号，可以发到 B 站私信", open, func() { f.open = !open })
		if !k.probe {
			drawer(k.c, "feedback-drawer", open, func() { a.feedbackCard(k.c, k.ink) })
		}
		k.row("诊断日志", "netease.log 记录与网易云之间的请求和登录过程，不含 Cookie 原文；crash.log 记录闪退时的错误。遇到登录失效或闪退时，把这两个文件发给作者", func() {
			if k.button("diag-log", "在文件夹中显示", nil, false, false).Clicked() {
				if path := netease.DiagLogPath(); path != "" {
					mygo.Shell.ShowItemInFolder(path)
				}
			}
		})
	})
}
