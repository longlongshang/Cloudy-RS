package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
)

// The rows of a list with rows leaving are its items and those, each
// before the item that was after it.
func TestLeaveRowOrder(t *testing.T) {
	// Items 0..3 left; one leaving before item 1, two before item 3.
	ls := []*rowLeave{{at: 1, key: "a"}, {at: 3, key: "b"}, {at: 3, key: "c"}}
	want := []any{0, "a", 1, 2, "b", "c", 3}
	for r, w := range want {
		item, l := leaveRow(ls, r)
		got := any(item)
		if l != nil {
			got = l.key
		}
		if got != w {
			t.Errorf("row %d shows %v, want %v", r, got, w)
		}
	}
	// Noted as taken out together, by where they were.
	a := newTestApp()
	a.motion = motionFull
	a.rowsLeave("x", time.Now(), rowGone{index: 4, key: "e"}, rowGone{index: 1, key: "b"}, rowGone{index: 2, key: "c"})
	var at []int
	for _, l := range a.leaves["x"] {
		at = append(at, l.at)
	}
	if fmt.Sprint(at) != "[1 1 2]" {
		t.Errorf("before items %v, want [1 1 2]", at)
	}
}

// queueApp is an app playing the first of n songs, its queue shown.
func queueApp(n int) (*app, *ui.Tester) {
	a := playerBarLayoutApp()
	var songs []netease.Track
	for i := range n {
		songs = append(songs, netease.Track{ID: int64(100 + i), Name: fmt.Sprintf("第 %d 首", i+1), Artists: []netease.Artist{{Name: "某人"}},
			Album: netease.Album{PicURL: "bar-cover"}, Duration: 200000})
	}
	a.pl.Cue(songs)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Size(420, 640).Background(ui.RGBA(28, 28, 32, 1)).Children(func() { a.queuePane(c) })
	}, 420, 640)
	tt.Frame()
	tt.Frame()
	return a, tt
}

// Taken out of the queue, a song is gone at once, its row fading where it
// was as the rows after it close up, and gone too once they have.
func TestQueueRowLeaves(t *testing.T) {
	a, tt := queueApp(6)
	a.motion = motionFull
	r, ok := tt.Find("第 3 首")
	if !ok {
		t.Fatal("no row of 第 3 首")
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if err := tt.Click("从待播清单移除"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if n := len(a.pl.Queue()); n != 5 {
		t.Fatalf("%d songs left, want 5", n)
	}
	if len(a.leaves["queue"]) != 1 {
		t.Fatal("its row does not leave")
	}
	next, _ := tt.Find("第 4 首")
	if next.Y <= r.Y+1 {
		t.Errorf("the next row is at %v at once, where it was %v", next.Y, r.Y)
	}
	for range 10 {
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
	}
	if len(a.leaves["queue"]) != 0 {
		t.Error("its row never left")
	}
	if next, _ := tt.Find("第 4 首"); next.Y > r.Y+1 || next.Y < r.Y-1 {
		t.Errorf("the next row ends at %v, not in its place %v", next.Y, r.Y)
	}
	// With motion off, nothing is left behind.
	a.motion = motionOff
	r, _ = tt.Find("第 5 首")
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	tt.Click("从待播清单移除")
	tt.Frame()
	if len(a.leaves["queue"]) != 0 {
		t.Error("a row leaves with motion off")
	}
}

// With NM_FRAMES set, saves the queue as a song is taken out of it, every
// 30 ms.
func TestQueueRowLeaveFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("NM_FRAMES not set")
	}
	os.MkdirAll(dir, 0o755)
	a, tt := queueApp(7)
	a.motion = motionFull
	r, _ := tt.Find("第 3 首")
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	tt.Click("从待播清单移除")
	for i := range 12 {
		tt.Frame()
		f, _ := os.Create(filepath.Join(dir, fmt.Sprintf("queue-%02d.png", i)))
		png.Encode(f, tt.Image())
		f.Close()
		tt.Advance(30 * time.Millisecond)
	}
}

// A song taken out of the listener's playlist leaves its row where it
// was, the songs after it closing up; the list sorted again simply shows.
func TestPlaylistSongLeaves(t *testing.T) {
	removeFromPlaylist = func(int64, ...int64) error { return nil }
	defer func() { removeFromPlaylist = netease.RemoveFromPlaylist }()
	a := editTestApp()
	pl := a.playlists[10]
	for i := range 5 {
		pl.Tracks = append(pl.Tracks, netease.Track{ID: int64(30 + i), Name: fmt.Sprintf("歌 %d", i+1), Duration: 200000})
	}
	a.motion = motionFull
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Advance(time.Second)
	tt.Frame()
	was, ok := tt.Find("宝船")
	if !ok {
		t.Fatal("no row of 宝船")
	}
	next, _ := tt.Find("歌 1")
	a.removeFrom(10, &pl.Tracks[1])
	tt.Frame()
	if ls := a.leaves["tracks"]; len(ls) != 1 || ls[0].item.(trackGhost).track.ID != 2 {
		t.Fatalf("leaving %v", ls)
	}
	if now, _ := tt.Find("歌 1"); now.Y <= was.Y+1 {
		t.Errorf("the next song is at %v at once; it was at %v, the one gone at %v", now.Y, next.Y, was.Y)
	}
	for range 10 {
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
	}
	if now, _ := tt.Find("歌 1"); len(a.leaves["tracks"]) != 0 || now.Y < was.Y-1 || now.Y > was.Y+1 {
		t.Errorf("after: leaving %d, the next song at %v, want %v", len(a.leaves["tracks"]), now.Y, was.Y)
	}
	// Sorted again, nothing leaves.
	a.plView.sort = 1
	tt.Frame()
	tt.Frame()
	if len(a.leaves["tracks"]) != 0 {
		t.Error("sorting the list sent rows away")
	}
}

// With NM_FRAMES set, saves the listener's playlist as a song is taken out
// of it under the pointer, every 30 ms, light and dark.
func TestPlaylistSongLeaveFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("NM_FRAMES not set")
	}
	os.MkdirAll(dir, 0o755)
	removeFromPlaylist = func(int64, ...int64) error { return nil }
	defer func() { removeFromPlaylist = netease.RemoveFromPlaylist }()
	for _, dark := range []bool{false, true} {
		a := editTestApp()
		pl := a.playlists[10]
		for i := range 6 {
			pl.Tracks = append(pl.Tracks, netease.Track{ID: int64(30 + i), Name: fmt.Sprintf("歌 %d", i+1), Artists: []netease.Artist{{Name: "某人"}}, Duration: 200000})
		}
		a.motion = motionFull
		tt := ui.NewTester(func(c *ui.Context) {
			a.pal = paletteFor(c.Theme())
			a.view(c)
		}, 1100, 760)
		tt.SetDark(dark)
		tt.Advance(time.Second)
		tt.Frame()
		r, _ := tt.Find("宝船")
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		a.removeFrom(10, &pl.Tracks[1])
		theme := map[bool]string{false: "light", true: "dark"}[dark]
		for i := range 12 {
			tt.Frame()
			f, _ := os.Create(filepath.Join(dir, fmt.Sprintf("%s-list-%02d.png", theme, i)))
			png.Encode(f, tt.Image())
			f.Close()
			tt.Advance(30 * time.Millisecond)
		}
	}
}

// The listener's comment deleted leaves where it was, the next closing up.
func TestDeletedCommentLeaves(t *testing.T) {
	asked := make(chan int64, 2)
	deleteComment = func(thread string, id int64) error { asked <- id; return nil }
	defer func() { deleteComment = netease.DeleteComment }()
	a, tt, _ := coverApp(t)
	tt.SetPreferences(ui.Preferences{})
	a.profile = &netease.Profile{UserID: 1}
	other := netease.Comment{ID: 8, Content: "好听"}
	other.User.ID, other.User.Nickname = 2, "别人"
	own := netease.Comment{ID: 9, Content: "我的"}
	own.User.ID, own.User.Nickname = 1, "我"
	a.comments = commentState{track: 2, thread: "R_SO_4_2", loaded: true, total: 2,
		latest: []netease.Comment{own, other}}
	a.comments.newest = true
	a.npComments = true
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	was, _ := tt.Find("我的")
	tt.Click("删除评论")
	tt.Frame()
	if err := tt.Click("确认删除评论"); err != nil {
		t.Fatal(err)
	}
	wait(t, asked, "the delete")
	tt.Frame()
	if ls := a.leaves["comments:R_SO_4_2"]; len(ls) != 1 || ls[0].key != int64(9) {
		t.Fatalf("leaving %v", ls)
	}
	for range 10 {
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
	}
	if now, _ := tt.Find("好听"); len(a.leaves["comments:R_SO_4_2"]) != 0 || now.Y > was.Y+30 {
		t.Errorf("after: leaving %d, the next comment's text at %v, the one gone's was at %v", len(a.leaves["comments:R_SO_4_2"]), now.Y, was.Y)
	}
}

// From the bar's queue pane, a song's menu takes it out at once and the pane
// stays: with motion off the pane used to close on the press on the menu,
// and the song stayed queued until the pane opened again (#305).
func TestQueuePaneMenuRemoves(t *testing.T) {
	for _, motion := range []string{"off", "full"} {
		t.Run(motion, func(t *testing.T) {
			a := editTestApp()
			a.settings.Motion = motion
			var songs []netease.Track
			for i := range 6 {
				songs = append(songs, netease.Track{ID: int64(100 + i), Name: fmt.Sprintf("第 %d 首", i+1), Duration: 200000})
			}
			a.pl.PlayQueue(songs, 0)
			tt := ui.NewTester(a.view, 1200, 800)
			tt.Advance(time.Second)
			if err := tt.Click("播放列表"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			if err := tt.RightClick("第 3 首"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			// The rows' ✕ share the item's name: the item is the menu's
			// first, a row above 一起听…, the first of the song's own.
			together, ok1 := tt.Find("一起听…")
			next, ok2 := tt.Find("下一首播放")
			if !ok1 || !ok2 || !a.menu.open {
				t.Fatalf("no song menu: %q", tt.Texts())
			}
			tt.ClickAt(together.X+together.W/2, together.Y-(next.Y-together.Y)+together.H/2)
			tt.Frame()
			for _, tr := range a.pl.Queue() {
				if tr.ID == 102 {
					t.Fatalf("第 3 首 is still queued: %d songs", len(a.pl.Queue()))
				}
			}
			if len(a.pl.Queue()) != 5 || !a.more.queue.open {
				t.Errorf("%d songs, pane open %v", len(a.pl.Queue()), a.more.queue.open)
			}
			tt.Advance(time.Second)
			if len(a.pl.Queue()) != 5 {
				t.Errorf("%d songs once settled, want 5", len(a.pl.Queue()))
			}
		})
	}
}

// Asked for while no queue was built, a song still goes by the end of the
// frame, and only once.
func TestQueueTakeOutWithoutRows(t *testing.T) {
	a := newTestApp()
	var songs []netease.Track
	for i := range 4 {
		songs = append(songs, netease.Track{ID: int64(100 + i), Duration: 200000})
	}
	a.pl.PlayQueue(songs, 0)
	a.queueTakeOut = append(a.queueTakeOut, songs[2])
	a.settleQueueTakeOut()
	if n := len(a.pl.Queue()); n != 3 || len(a.queueTakeOut) != 0 {
		t.Fatalf("%d songs, %d waiting", n, len(a.queueTakeOut))
	}
	a.pl.AddToQueue([]netease.Track{songs[2]})
	a.settleQueueTakeOut()
	if n := len(a.pl.Queue()); n != 4 {
		t.Fatalf("added back, %d songs, want 4", n)
	}
}
