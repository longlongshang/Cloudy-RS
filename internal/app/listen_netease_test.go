package app

import (
	"errors"
	"testing"
	"time"

	"netease-music-mygo/internal/netease"
)

// A week's length is NetEase's only when it was told of every play Cloudy
// kept of it: otherwise its figure would leave out what was heard here.
func TestWeekHeardTakesNetEaseWhenToldOfAll(t *testing.T) {
	dir := t.TempDir()
	old := listenDir
	listenDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { listenDir = old })
	// The week files are written off the main thread: let them finish
	// before the folder is taken away.
	t.Cleanup(ledgerWrites.pending.Wait)
	a := newTestApp()
	a.profile = &netease.Profile{UserID: 42}
	sun := time.Date(2026, 11, 29, 0, 0, 0, 0, beijing)
	phone := playAt(song(1, "phone"), sun.Add(time.Hour), 100, "phone")
	here := playAt(song(2, "here"), sun.Add(25*time.Hour), 200, "")
	here.Told = true
	withPlays(a, phone, here)

	// Nothing from NetEase yet: the ledger's.
	if secs, _, ne := a.weekHeard(a.report(sun)); ne || secs != 300 {
		t.Fatalf("before NetEase answers: %d %v", secs, ne)
	}
	a.gotNetWeek(sun, [7]int{3, 62}, true, nil)
	secs, days, ne := a.weekHeard(a.report(sun))
	if !ne || secs != 65*60 || days != [7]int{180, 3720} {
		t.Fatalf("NetEase's: %d %v %v", secs, days, ne)
	}
	// A failure, or a report without figures, keeps what was had; and it is
	// still there after a restart.
	a.gotNetWeek(sun, [7]int{}, false, errors.New("offline"))
	a.gotNetWeek(sun, [7]int{}, false, nil)
	a.listen.loaded = false
	if w := a.ledger().netWeeks[sun.Unix()]; !w.OK || w.Days != [7]int{3, 62} {
		t.Fatalf("kept %+v", w)
	}

	// A play NetEase was not told of puts the week back on the ledger.
	withPlays(a, phone, here)
	a.listen.netWeeks = readNetWeeks(42)
	a.untold(2)
	if secs, _, ne := a.weekHeard(a.report(sun)); ne || secs != 300 {
		t.Fatalf("after a failed telling: %d %v", secs, ne)
	}
}

func TestSameSpanChange(t *testing.T) {
	r, last := &weekReport{}, &weekReport{}
	days, lastDays := [7]int{600, 600, 6000}, [7]int{300, 300, 60}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, beijing)
	// NetEase's figures compare whole days, up to yesterday.
	if got := sameSpanChange(r, last, days, lastDays, true, true, 2, now); got != "比上周同期 +100%" {
		t.Fatalf("got %q", got)
	}
	// One week NetEase's and the other the ledger's do not compare.
	if got := sameSpanChange(r, last, days, lastDays, true, false, 2, now); got != "" {
		t.Fatalf("mixed: %q", got)
	}
	// Nothing has gone by on Sunday.
	if got := sameSpanChange(r, last, days, lastDays, true, true, 0, now); got != "" {
		t.Fatalf("sunday: %q", got)
	}
}
