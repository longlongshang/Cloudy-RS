package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"netease-music-mygo/internal/netease"
)

// A ledger kept in weeks from Monday moves into weeks from Sunday when it
// is read: every play once, in the week it is in now, and the old files go.
func TestListenMovesWeeksToSunday(t *testing.T) {
	dir := t.TempDir()
	old := listenDir
	listenDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { listenDir = old })
	account := filepath.Join(dir, "42")
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	mon := time.Date(2026, 11, 23, 0, 0, 0, 0, beijing)
	sat := playAt(song(1, "saturday"), mon.Add(-36*time.Hour), 100, "")
	monday := playAt(song(2, "monday"), mon.Add(time.Hour), 100, "android")
	sunday := playAt(song(3, "sunday"), mon.Add(6*24*time.Hour+time.Hour), 100, "")
	write := func(start time.Time, plays ...listenEntry) {
		b, _ := json.Marshal(plays)
		if err := os.WriteFile(filepath.Join(account, weekFile(start)), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(mon.AddDate(0, 0, -7), sat)
	write(mon, monday, sunday)
	// An older Cloudy wrote the Sunday file too, with a play the Monday file
	// also has.
	write(time.Date(2026, 11, 29, 0, 0, 0, 0, beijing), sunday)

	plays, _ := readLedger(42)
	if want := []listenEntry{sat, monday, sunday}; !reflect.DeepEqual(plays, want) {
		t.Fatalf("read %v, want %v", plays, want)
	}
	files, _ := filepath.Glob(filepath.Join(account, "week-*.json"))
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	if strings.Join(names, " ") != "week-2026-11-15.json week-2026-11-22.json week-2026-11-29.json" {
		t.Fatalf("files %v", names)
	}
	read := func(name string) []listenEntry {
		b, _ := os.ReadFile(filepath.Join(account, name))
		var week []listenEntry
		json.Unmarshal(b, &week)
		return week
	}
	if w := read("week-2026-11-15.json"); !reflect.DeepEqual(w, []listenEntry{sat}) {
		t.Fatalf("week 11-15 %v", w)
	}
	if w := read("week-2026-11-22.json"); !reflect.DeepEqual(w, []listenEntry{monday}) {
		t.Fatalf("week 11-22 %v", w)
	}
	if w := read("week-2026-11-29.json"); !reflect.DeepEqual(w, []listenEntry{sunday}) {
		t.Fatalf("week 11-29 %v", w)
	}
	if note, _ := os.ReadFile(filepath.Join(account, "ledger.log")); !strings.Contains(string(note), "weeks now begin on Sunday: 3 plays moved out of 2 files") {
		t.Fatalf("ledger.log %q", note)
	}
	// Read again, nothing moves.
	if again, _ := readLedger(42); !reflect.DeepEqual(again, plays) {
		t.Fatalf("again %v", again)
	}
}

// NetEase's full play record, the latest first: as many pages as asked.
func fakeListens(t *testing.T, all []netease.Listen) *int {
	asked := 0
	old := listensFor
	listensFor = func(cursor string, size int) ([]netease.Listen, string, error) {
		asked++
		from := 0
		if cursor != "" {
			at, _ := time.Parse(time.RFC3339Nano, cursor)
			for from < len(all) && !all[from].At.Before(at) {
				from++
			}
		}
		to := min(from+size, len(all))
		next := ""
		if to < len(all) {
			next = all[to-1].At.Format(time.RFC3339Nano)
		}
		return all[from:to], next, nil
	}
	t.Cleanup(func() { listensFor = old })
	return &asked
}

// The play record takes the place of what the recent plays filled in, over
// the time it covers: every play of the other devices heard 30 seconds or
// more, once; not Cloudy's own, which it told NetEase of; and what came
// from the recent plays before goes, but what is older than the record.
func TestListenFillsInFromPlayRecord(t *testing.T) {
	dir := t.TempDir()
	old := listenDir
	listenDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { listenDir = old })
	a := newTestApp()
	a.profile = &netease.Profile{UserID: 42}
	x := netease.Track{ID: 7, Name: "Slow Motion", Duration: 205000}
	y := netease.Track{ID: 8, Name: "風になる", Duration: 249000}
	sun := time.Date(2026, 11, 29, 0, 0, 0, 0, beijing)
	ours := playAt(x, sun.Add(10*time.Hour), 205, "")
	// Filled in from the recent plays: one in the record's time, its time
	// off by some seconds; one older than the record.
	recent := playAt(y, sun.Add(12*time.Hour+40*time.Second), 249, "android")
	older := playAt(y, sun.Add(-48*time.Hour), 249, "android")
	withPlays(a, older, ours, recent)
	a.listen.since = sun.UnixMilli()

	record := []netease.Listen{
		{Track: y, At: sun.Add(30 * time.Hour), Device: "nya", DeviceID: "p", Kind: "phone", Effective: true},
		{Track: x, At: sun.Add(20 * time.Hour), Device: "26065", DeviceID: "c", Kind: "pc", Effective: false},
		{Track: y, At: sun.Add(12 * time.Hour), Device: "nya", DeviceID: "p", Kind: "phone", Effective: true},
		// Cloudy's own, told as it ended.
		{Track: x, At: sun.Add(10*time.Hour + 205*time.Second), Device: "pc", DeviceID: "u", Effective: true},
		{Track: x, At: sun.Add(-time.Hour), Device: "26065", DeviceID: "c", Kind: "pc", Effective: true},
	}
	asked := fakeListens(t, record)
	listens, err := fetchListens(time.Time{})
	if err != nil || len(listens) != len(record) || *asked != 1 {
		t.Fatalf("fetched %d, asked %d, %v", len(listens), *asked, err)
	}
	a.mergeListens(listens)
	got := a.listen.plays
	if len(got) != 5 {
		t.Fatalf("ledger %+v", got)
	}
	want := []struct {
		id  int64
		at  time.Time
		dev string
	}{
		{8, sun.Add(-48 * time.Hour), "android"},
		{7, sun.Add(-time.Hour), "pc"},
		{7, sun.Add(10 * time.Hour), ""},
		{8, sun.Add(12 * time.Hour), "phone"},
		{8, sun.Add(30 * time.Hour), "phone"},
	}
	for i, w := range want {
		if got[i].Track.ID != w.id || got[i].At != w.at.UnixMilli() || got[i].Dev != w.dev {
			t.Fatalf("play %d: %+v, want %+v", i, got[i], w)
		}
	}
	if got[3].DevID != "p" || got[3].Secs != 249 {
		t.Fatalf("from the record %+v", got[3])
	}
	if r := a.report(sun); r.phone != 2 || r.computer != 1 {
		t.Fatalf("phone %d computer %d", r.phone, r.computer)
	}

	// On disk, the recent plays' copy is gone for good: the write does not
	// take it back from the file.
	deadline := time.Now().Add(5 * time.Second)
	for {
		plays, _ := readLedger(42)
		if reflect.DeepEqual(plays, a.listen.plays) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("on disk %v, want %v", plays, a.listen.plays)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Asked again, nothing changes; and a sync from the latest play reads
	// back a day, not all of it.
	gen := a.listen.gen
	a.mergeListens(listens)
	if a.listen.gen != gen {
		t.Fatal("a second merge changed the ledger")
	}
	since := time.UnixMilli(latestListen(a.listen.plays)).Add(-listensOverlap)
	if !since.Equal(sun.Add(6 * time.Hour)) {
		t.Fatalf("since %v", since)
	}
}

// A sync stops at the first page older than since.
func TestListenFetchStopsAtSince(t *testing.T) {
	start := time.Date(2026, 12, 6, 0, 0, 0, 0, beijing)
	var all []netease.Listen
	for i := range 450 {
		all = append(all, netease.Listen{Track: song(int64(i+1), "s"), At: start.Add(-time.Duration(i) * time.Hour), Effective: true})
	}
	asked := fakeListens(t, all)
	got, err := fetchListens(start.Add(-150 * time.Hour))
	if err != nil || *asked != 2 || len(got) != 200 {
		t.Fatalf("asked %d pages, got %d, %v", *asked, len(got), err)
	}
	*asked = 0
	if got, _ := fetchListens(time.Time{}); *asked != 5 || len(got) != 450 {
		t.Fatalf("all: asked %d, got %d", *asked, len(got))
	}
}
