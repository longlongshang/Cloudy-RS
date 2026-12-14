package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
)

// dislikeKind is what not liking tr tells NetEase, if anything: the
// personal FM playing it, or the day's recommendation it is one of.
func (a *app) dislikeKind(tr *netease.Track) (label string, do func()) {
	if a.profile == nil || tr == nil || tr.ProgramID != 0 || tr.ID <= 0 {
		return "", nil
	}
	if cur := a.pl.Current(); cur != nil && cur.ID == tr.ID && strings.HasPrefix(a.pl.Radio(), "fm:") {
		return "不喜欢", a.trashFM
	}
	if slices.ContainsFunc(a.daily, func(d netease.Track) bool { return d.ID == tr.ID }) {
		song := *tr
		return "不感兴趣", func() { a.dislikeDaily(song) }
	}
	return "", nil
}

// npAddButton is, by the heart in Now Playing, 添加到歌单 for the song
// playing (#403): where 不感兴趣 stood for the FM and the day's songs, which
// the song's menu keeps.
func (a *app) npAddButton(c *ui.Context, tr *netease.Track, size float32, color ui.Color) {
	if tr == nil || tr.ProgramID != 0 || tr.ID <= 0 {
		return
	}
	// In a slot as wide as the heart's and the comments', which it stands
	// by, at the same steps.
	ui.Box(c.Key("add-slot")).Width(countSlot(size, true)).Shrink(0).Children(func() {
		b := iconButton(c.Key("add-to-playlist"), iconBarAdd, size, color, "添加到歌单").Size(size+16, size+16)
		if b.Clicked() {
			a.addToPlaylistMenu(b, tr)
		}
	})
}

// dislikeDaily takes song out of the day's songs, and puts in its place
// the one NetEase gives for it. Playing, it goes on to the next.
func (a *app) dislikeDaily(song netease.Track) {
	at := slices.IndexFunc(a.daily, func(d netease.Track) bool { return d.ID == song.ID })
	if at < 0 {
		return
	}
	if cur := a.pl.Current(); cur != nil && cur.ID == song.ID {
		a.pl.Next()
	}
	a.daily = slices.Delete(slices.Clone(a.daily), at, at+1)
	a.toast = "已减少推荐：" + song.Name
	a.redraw()
	go func() {
		next, ok, err := dailyDislike(song.ID)
		a.post(func() { a.dailyReplaced(at, next, ok, err) })
	}()
}

// dailyReplaced puts next where the song not liked was, at, as NetEase
// answered.
func (a *app) dailyReplaced(at int, next netease.Track, ok bool, err error) {
	switch {
	case err != nil:
		a.toast = "没能告诉网易云：" + err.Error()
	case ok && !slices.ContainsFunc(a.daily, func(d netease.Track) bool { return d.ID == next.ID }):
		a.daily = slices.Insert(slices.Clone(a.daily), min(at, len(a.daily)), next)
	}
	a.redraw()
}

// dailyDislike is netease.DailyDislike, for the tests to replace.
var dailyDislike = netease.DailyDislike
