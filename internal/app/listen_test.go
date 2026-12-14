package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"netease-music-mygo/internal/netease"
)

// Tests keep no ledger on disk, never the developer's: one that wants it
// gives listenDir a folder of its own.
func init() {
	listenDir = func() (string, error) { return "", errors.New("tests keep no ledger") }
	weekMinutes = func(time.Time, bool) ([7]int, bool, error) { return [7]int{}, false, nil }
}

// withPlays gives a the ledger plays, kept since long ago.
func withPlays(a *app, plays ...listenEntry) {
	sortPlays(plays)
	a.listen = listenState{uid: a.listenAccount(), loaded: true, since: 1, plays: plays, gen: 1}
}

// playAt is a play of t at, heard secs, on dev ("" for Cloudy).
func playAt(t netease.Track, at time.Time, secs int, dev string) listenEntry {
	return listenEntry{Track: t, At: at.UnixMilli(), Secs: secs, Dev: dev}
}

// The weeks are those of NetEase's 听歌足迹: Sunday to Saturday, turning at
// Beijing's midnight, whatever the clock of the computer.
func TestListenWeekIsBeijings(t *testing.T) {
	la, _ := time.LoadLocation("America/Los_Angeles")
	// Saturday 07:59 in Los Angeles is Saturday 23:59 in Beijing: the week
	// of Sunday 11-22. A minute later it is Sunday in Beijing.
	sat := time.Date(2026, 11, 28, 7, 59, 0, 0, la)
	if got := weekStartOf(sat); !got.Equal(time.Date(2026, 11, 22, 0, 0, 0, 0, beijing)) {
		t.Fatalf("week of %v: %v", sat, got)
	}
	if got := weekStartOf(sat.Add(time.Minute)); !got.Equal(time.Date(2026, 11, 29, 0, 0, 0, 0, beijing)) {
		t.Fatalf("a minute later: %v", got)
	}
	if weekRange(weekStartOf(sat)) != "11.22 – 11.28" || weekdayOf(sat) != 6 || weekdayOf(sat.Add(time.Minute)) != 0 {
		t.Fatalf("%q %d", weekRange(weekStartOf(sat)), weekdayOf(sat))
	}
	// The week from Sunday 11-22 is ISO week 48, that of its Monday.
	if n := weekNumber(weekStartOf(sat)); n != 48 {
		t.Fatalf("week number %d", n)
	}
	if weekLength(380*60) != "6 小时 20 分" || weekLength(35*60) != "35 分钟" || weekLength(120*60) != "2 小时" {
		t.Fatal(weekLength(380 * 60))
	}
}

// What NetEase's recent plays add: the other devices' plays, once each;
// not Cloudy's own, which it told NetEase of as it ended them.
func TestListenFillsInOtherDevices(t *testing.T) {
	song := netease.Track{ID: 7, Name: "Slow Motion", Duration: 205000}
	other := netease.Track{ID: 8, Name: "風になる", Duration: 249000}
	start := time.Date(2026, 11, 24, 12, 0, 0, 0, beijing)
	ours := playAt(song, start, 205, "")
	recent := []netease.Play{
		// Cloudy's own, told as it ended.
		{Track: song, At: start.Add(205 * time.Second), Device: "osx"},
		// The same song on the phone the next day.
		{Track: song, At: start.Add(24 * time.Hour), Device: "android"},
		{Track: other, At: start.Add(-time.Hour), Device: "pc"},
		// An episode is not a song.
		{Track: netease.Track{ID: 9, ProgramID: 3}, At: start, Device: "iphone"},
	}
	added := newPlays([]listenEntry{ours}, recent)
	if len(added) != 2 || added[0].Dev != "android" || added[0].Secs != 205 || added[1].Track.ID != 8 {
		t.Fatalf("added %+v", added)
	}
	// Asked again, nothing is new.
	if again := newPlays(append([]listenEntry{ours}, added...), recent); len(again) != 0 {
		t.Fatalf("again %+v", again)
	}
}

// A week's report: how long, the songs most played first, each day, the
// singers, where it was played, and the song played most in a day.
func TestListenWeekReport(t *testing.T) {
	a := newTestApp()
	a.profile = &netease.Profile{UserID: 1}
	ar := func(name string) []netease.Artist { return []netease.Artist{{ID: int64(len(name)), Name: name}} }
	x := netease.Track{ID: 1, Name: "Crucified", Artists: ar("Army of Lovers"), Album: netease.Album{ID: 11, Name: "Big Battle of Egos"}, Duration: 213000}
	y := netease.Track{ID: 2, Name: "Cruel Summer", Artists: ar("Taylor Swift"), Album: netease.Album{ID: 12, Name: "Lover"}, Duration: 178000}
	mon := time.Date(2026, 11, 22, 0, 0, 0, 0, beijing) // a Sunday
	withPlays(a,
		playAt(x, mon.Add(9*time.Hour), 213, ""),
		playAt(x, mon.Add(10*time.Hour), 213, ""),
		playAt(x, mon.Add(26*time.Hour), 100, "android"),
		playAt(y, mon.Add(30*time.Hour), 178, "iphone"),
		// The Saturday before, and the Sunday after: other weeks.
		playAt(y, mon.Add(-time.Minute), 178, ""),
		playAt(y, mon.AddDate(0, 0, 7), 178, ""),
	)
	// The Saturday before comes first.
	a.listen.plays[1].Src, a.listen.plays[2].Src = "daily", "playlist"
	r := a.report(mon)
	if r.count != 4 || r.secs != 213+213+100+178 || len(r.songs) != 2 || r.songs[0].Track.ID != 1 || r.songs[0].Plays != 3 {
		t.Fatalf("report %+v", r)
	}
	if r.days[0] != 426 || r.days[1] != 278 || r.phone != 2 || r.computer != 2 {
		t.Fatalf("days %v, phone %d, computer %d", r.days, r.phone, r.computer)
	}
	if r.artists[0].Name != "Army of Lovers" || r.artists[0].Plays != 3 || r.albums[0].Name != "Big Battle of Egos" {
		t.Fatalf("artists %+v albums %+v", r.artists, r.albums)
	}
	if r.loop.Track.ID != 1 || r.loop.Plays != 2 || !r.loopDay.Equal(mon) {
		t.Fatalf("loop %+v on %v", r.loop, r.loopDay)
	}
	if len(r.sources) != 2 || r.sources[0].Plays != 1 {
		t.Fatalf("sources %+v", r.sources)
	}
	// Each week once: the one before has the Saturday's play only.
	if before := a.report(mon.AddDate(0, 0, -7)); before.count != 1 || a.report(mon) != r {
		t.Fatalf("week before %d", before.count)
	}
	// A new play is worked out at once.
	a.keepPlay(playAt(y, mon.Add(40*time.Hour), 178, ""))
	if r2 := a.report(mon); r2.count != 5 || r2 == r {
		t.Fatalf("after a play: %d", r2.count)
	}
	days := listenDays(a.listen.plays)
	if n, from := streakTo(days, mon.Add(41*time.Hour)); n != 3 || !from.Equal(mon.AddDate(0, 0, -1)) {
		t.Fatalf("streak %d from %v", n, from)
	}
	if longestStreak(days) != 3 {
		t.Fatalf("longest %d", longestStreak(days))
	}
}

// A song heard in Cloudy goes in the ledger, which keeps it on disk by
// week, per account; one skipped before half a minute does not.
func TestListenKeepsPlays(t *testing.T) {
	dir := t.TempDir()
	old := listenDir
	listenDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { listenDir = old })
	a := newTestApp()
	a.profile = &netease.Profile{UserID: 42}
	song := netease.Track{ID: 5, Name: "英雄", Duration: 202000}
	now := time.Date(2026, 11, 25, 20, 0, 0, 0, beijing)
	a.listen.src = "search"
	a.keepListened(song, 20*time.Second, false, false, now)
	a.keepListened(song, 90*time.Second, false, false, now)
	a.keepListened(song, 202*time.Second, true, false, now.Add(time.Hour))
	a.keepListened(netease.Track{ID: 6, ProgramID: 9, Duration: 600000}, time.Minute, true, false, now)
	l := a.ledger()
	if len(l.plays) != 2 || l.plays[0].Secs != 90 || l.plays[1].Secs != 202 || l.plays[0].Src != "search" {
		t.Fatalf("plays %+v", l.plays)
	}
	// The writes run off the main thread.
	file := filepath.Join(dir, "42", "week-2026-11-22.json")
	deadline := time.Now().Add(5 * time.Second)
	for {
		plays, since := readLedger(42)
		if len(plays) == 2 && since > 0 {
			break
		}
		if time.Now().After(deadline) {
			b, _ := os.ReadFile(file)
			t.Fatalf("on disk %d plays, since %d: %s", len(plays), since, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Another account has its own.
	a.profile = &netease.Profile{UserID: 43}
	if l := a.ledger(); l.uid != 43 || len(l.plays) != 0 {
		t.Fatalf("account 43: %+v", l.plays)
	}
}

// Two copies of Cloudy on the same data each wrote the week from what they
// had read at start, and each write took the other's plays off the disk.
// What the file holds that the ledger has not now comes into it before the
// write, and ledger.log tells of it.
func TestListenKeepsAnotherCopysPlays(t *testing.T) {
	dir := t.TempDir()
	old := listenDir
	listenDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { listenDir = old })
	mon := time.Date(2026, 11, 29, 0, 0, 0, 0, beijing) // a Sunday
	a := newTestApp()
	a.profile = &netease.Profile{UserID: 42}
	first := playAt(song(1, "one"), mon.Add(time.Hour), 200, "")
	a.keepPlay(first)
	week := filepath.Join(dir, "42", weekFile(mon))
	waitFor := func(want []listenEntry) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			plays, _ := readLedger(42)
			if reflect.DeepEqual(plays, want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("on disk %v, want %v", plays, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitFor([]listenEntry{first})
	// The other copy, on the same disk, keeps a play of its own.
	theirs := playAt(song(2, "two"), mon.Add(2*time.Hour), 6*3600, "android")
	b, _ := json.Marshal([]listenEntry{first, theirs})
	if err := writeFileAtomic(week, b, 0o600); err != nil {
		t.Fatal(err)
	}
	mine := playAt(song(3, "three"), mon.Add(3*time.Hour), 180, "")
	a.keepPlay(mine)
	want := []listenEntry{first, theirs, mine}
	if !reflect.DeepEqual(a.listen.plays, want) {
		t.Fatalf("ledger %v, want %v", a.listen.plays, want)
	}
	waitFor(want)
	if r := a.report(mon); r.secs != 200+6*3600+180 {
		t.Fatalf("week %d s", r.secs)
	}
	note, err := os.ReadFile(filepath.Join(dir, "42", "ledger.log"))
	if err != nil || !strings.Contains(string(note), "load (account was 0)") || !strings.Contains(string(note), "held 1 plays the ledger had not") || !strings.Contains(string(note), "week 11-29: 3 plays") {
		t.Fatalf("ledger.log %q, %v", note, err)
	}
}

// Losing a ledger's metadata used to replace intact weekly plays with the shared recent history.
func TestListenRepairsMetaAndKeepsWeeks(t *testing.T) {
	for name, meta := range map[string]string{
		"missing":     "",
		"malformed":   "{",
		"bad type":    `{"since":42,"since":"invalid"}`,
		"nonpositive": `{"since":-1}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			old := listenDir
			listenDir = func() (string, error) { return dir, nil }
			t.Cleanup(func() { listenDir = old })
			history := tempHistory(t)
			mon := time.Date(2026, 11, 22, 0, 0, 0, 0, beijing) // a Sunday
			write := func(path string, value any) []byte {
				t.Helper()
				b, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				if err := writeFileAtomic(path, b, 0o600); err != nil {
					t.Fatal(err)
				}
				return b
			}
			write(history, []playedSong{{Track: song(99, "shared"), At: mon.Add(time.Hour).UnixMilli()}})
			account := filepath.Join(dir, "42")
			currentWeek := filepath.Join(account, weekFile(mon))
			previousWeek := filepath.Join(account, weekFile(mon.AddDate(0, 0, -7)))
			x := song(5, "repeat")
			older := playAt(song(6, "other week"), mon.Add(-time.Hour), 47, "pc")
			first := playAt(x, mon.Add(time.Hour), 90, "")
			first.Src = "playlist"
			second := playAt(x, mon.Add(2*time.Hour), 200, "android")
			previousBytes := write(previousWeek, []listenEntry{older})
			currentBytes := write(currentWeek, []listenEntry{first, second})
			if meta != "" {
				if err := os.WriteFile(filepath.Join(account, "meta.json"), []byte(meta), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			a := newTestApp()
			a.recent.loaded = false
			a.profile = &netease.Profile{UserID: 42}
			want := []listenEntry{older, first, second}
			started := time.Now().UnixMilli()
			l := a.ledger()
			if !reflect.DeepEqual(l.plays, want) || l.since < started {
				t.Fatalf("recovered %v since %d, want %v and a new coverage date", l.plays, l.since, want)
			}
			if got, err := os.ReadFile(currentWeek); err != nil || string(got) != string(currentBytes) {
				t.Fatalf("metadata repair changed intact week: %s, %v", got, err)
			}
			if _, since := readLedger(42); since != l.since {
				t.Fatalf("repaired metadata records %d, want %d", since, l.since)
			}

			third := playAt(x, mon.Add(3*time.Hour), 64, "")
			third.Src = "search"
			a.keepPlay(third)
			want = append(want, third)
			deadline := time.Now().Add(5 * time.Second)
			for {
				plays, _ := readLedger(42)
				if reflect.DeepEqual(plays, want) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("week append on disk: %v, want %v", plays, want)
				}
				time.Sleep(20 * time.Millisecond)
			}
			b := newTestApp()
			b.profile = a.profile
			if got := b.ledger(); !reflect.DeepEqual(got.plays, want) || got.since != l.since {
				t.Fatalf("reopened ledger: %v since %d, want %v since %d", got.plays, got.since, want, l.since)
			}
			if got, err := os.ReadFile(previousWeek); err != nil || string(got) != string(previousBytes) {
				t.Fatalf("append changed a different week: %s, %v", got, err)
			}

			b.profile = &netease.Profile{UserID: 43}
			b.recent.loaded = false
			if got := b.ledger(); len(got.plays) != 0 {
				t.Fatalf("new account imported shared history: %v", got.plays)
			}
			b.loadHistory()
			if len(b.recent.played) != 1 || b.recent.played[0].Track.ID != 99 {
				t.Fatalf("shared history was lost: %v", b.recent.played)
			}
		})
	}
}
