package app

import (
	"fmt"
	"testing"
	"time"

	"netease-music-mygo/internal/netease"
)

// Plays count on NetEase only when the listener turned it on, signed in,
// for NetEase songs heard to their end or for half a minute: a skip, an
// episode or a file of their own does not.
func TestScrobble(t *testing.T) {
	old := scrobble
	defer func() { scrobble = old }()
	defer func(works bool) { scrobbleWorks = works }(scrobbleWorks)
	defer func(way string) { netease.ScrobbleWay = way }(netease.ScrobbleWay)
	netease.ScrobbleWay = "weblog"
	got := make(chan [2]int64, 8)
	scrobble = func(id, source int64, seconds int) error {
		got <- [2]int64{id, int64(seconds)}
		return nil
	}
	a := newTestApp()
	a.settings = defaultSettings()
	song := netease.Track{ID: 7, Duration: 200000}
	a.profile = &netease.Profile{UserID: 1}
	a.listened(song, time.Minute, false)
	select {
	case <-got:
		t.Fatal("told NetEase with the setting off")
	case <-time.After(50 * time.Millisecond):
	}
	a.settings.Scrobble = true
	scrobbleWorks = false
	// Hidden: not told even when turned on.
	a.listened(song, time.Minute, true)
	select {
	case <-got:
		t.Fatal("told NetEase while the setting is hidden")
	case <-time.After(50 * time.Millisecond):
	}
	scrobbleWorks = true
	for _, c := range []struct {
		tr     netease.Track
		played time.Duration
		ended  bool
	}{
		{song, 10 * time.Second, false},
		{netease.Track{ID: 8, ProgramID: 3}, time.Minute, true},
		{netease.Track{ID: -9, LocalPath: "a.mp3"}, time.Minute, true},
	} {
		a.listened(c.tr, c.played, c.ended)
	}
	a.listened(song, 40*time.Second, false)
	a.listened(song, 150*time.Second, true)
	// Each goes on its own, in either order.
	want := map[[2]int64]bool{{7, 40}: true, {7, 200}: true}
	for range len(want) {
		select {
		case g := <-got:
			if !want[g] {
				t.Errorf("told %v", g)
			}
			delete(want, g)
		case <-time.After(time.Second):
			t.Fatalf("not told %v", want)
		}
	}
	select {
	case g := <-got:
		t.Errorf("also told %v", g)
	case <-time.After(50 * time.Millisecond):
	}
}

// As the desktop client, every song whose start was told has its end told,
// in order after it, however short; one whose start was not, as it was
// turned on while it played, is not told at all.
func TestScrobbleNCBLEnds(t *testing.T) {
	oldStart, oldEnd := scrobbleStart, scrobbleEnd
	defer func() { scrobbleStart, scrobbleEnd = oldStart, oldEnd }()
	defer func(way string) { netease.ScrobbleWay = way }(netease.ScrobbleWay)
	netease.ScrobbleWay = "ncbl"
	got := make(chan string, 8)
	scrobbleStart = func(p netease.ScrobblePlay) error {
		got <- fmt.Sprintf("start %d", p.ID)
		return nil
	}
	scrobbleEnd = func(p netease.ScrobblePlay, seconds int, ended bool) error {
		got <- fmt.Sprintf("end %d %d %v %s", p.ID, seconds, ended, p.Level)
		return nil
	}
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.Scrobble = true
	a.profile = &netease.Profile{UserID: 1}
	song := netease.Track{ID: 7, Duration: 200000}

	// Untold start: no end.
	a.listened(song, time.Minute, false)
	// Told start (as scrobbleStarted keeps it), then a skip at 3 s.
	a.scrobbleStart = scrobblePlayOf(song, "lossless")
	a.listened(song, 3*time.Second, false)
	if a.scrobbleStart.ID != 0 {
		t.Fatal("start kept after its end")
	}
	a.scrobbleStart = scrobblePlayOf(song, "")
	a.listened(song, 199*time.Second, true)
	// An episode is never told.
	a.scrobbleStart = scrobblePlayOf(netease.Track{ID: 8, ProgramID: 3}, "")
	a.listened(netease.Track{ID: 8, ProgramID: 3}, time.Minute, true)
	for _, want := range []string{"end 7 3 false lossless", "end 7 200 true "} {
		select {
		case g := <-got:
			if g != want {
				t.Errorf("told %q, want %q", g, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("not told %q", want)
		}
	}
	select {
	case g := <-got:
		t.Errorf("also told %v", g)
	case <-time.After(50 * time.Millisecond):
	}
}

// A song's start is told once it plays, once however often the player
// changes, at the level it streams at; not while it waits to play.
func TestScrobbleNCBLStarts(t *testing.T) {
	oldStart, oldEnd := scrobbleStart, scrobbleEnd
	defer func() { scrobbleStart, scrobbleEnd = oldStart, oldEnd }()
	scrobbleEnd = func(netease.ScrobblePlay, int, bool) error { return nil }
	defer func(way string) { netease.ScrobbleWay = way }(netease.ScrobbleWay)
	netease.ScrobbleWay = "ncbl"
	got := make(chan netease.ScrobblePlay, 8)
	scrobbleStart = func(p netease.ScrobblePlay) error {
		got <- p
		return nil
	}
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.Scrobble = true
	a.profile = &netease.Profile{UserID: 1}
	a.pl.Cue([]netease.Track{{ID: 7, Duration: 200000, Fee: 8}})
	a.scrobbleStarted()
	if a.scrobbleStart.ID != 0 {
		t.Fatal("told before it plays")
	}
	a.pl.SetStream(&netease.Stream{Level: "hires"})
	a.pl.Hold(0)
	a.scrobbleStarted()
	a.scrobbleStarted()
	select {
	case p := <-got:
		if p.ID != 7 || p.Level != "hires" || p.Fee != 8 || p.Duration != 200*time.Second {
			t.Errorf("told %+v", p)
		}
	case <-time.After(time.Second):
		t.Fatal("not told")
	}
	select {
	case p := <-got:
		t.Errorf("told again %+v", p)
	case <-time.After(50 * time.Millisecond):
	}
	// Once its end is told, it starts again: repeated.
	a.listened(*a.pl.Current(), time.Second, false)
	a.scrobbleStarted()
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Fatal("repeat not told")
	}
}

// Only the desktop client's log counts as told to NetEase, the web log's
// plays being dropped within a day.
func TestScrobbleToldOnlyAsDesktopClient(t *testing.T) {
	old := scrobble
	scrobble = func(int64, int64, int) error { return nil }
	defer func() { scrobble = old }()
	defer func(way string) { netease.ScrobbleWay = way }(netease.ScrobbleWay)
	netease.ScrobbleWay = "weblog"
	a := newTestApp()
	a.profile = &netease.Profile{UserID: 42}
	a.settings.Scrobble = true
	if a.listened(netease.Track{ID: 7, Duration: 200000}, time.Minute, false) {
		t.Fatal("a web log play counted as told")
	}
}
