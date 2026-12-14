package app

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/netease"
)

// 听歌账本: every song the listener plays in Cloudy, each time it is
// played, kept per account and per week in the user data directory; and
// what they play on their other devices, from NetEase's full play record,
// filled in as Cloudy runs. The weeks are those of NetEase's 听歌足迹:
// Sunday to Saturday by Beijing's clock, its days turning at Beijing's
// midnight.
//
// How long a week was listened to comes from NetEase where it was told of
// every play (listen_netease.go).

// listenEntry is one play of a song.
type listenEntry struct {
	Track netease.Track `json:"t"`
	// At is when it started, in Cloudy; for other devices, when NetEase
	// says they played it. Unix milliseconds.
	At int64 `json:"at"`
	// Secs is how long it was heard; for other devices, how long it is.
	Secs int `json:"s"`
	// Dev is the device NetEase names (android, iphone, pc, osx…), or ""
	// for Cloudy on this computer.
	Dev string `json:"d,omitempty"`
	// DevID is the device's in NetEase's full play record, for the plays
	// filled in from it; and only for them.
	DevID string `json:"di,omitempty"`
	// Src is where Cloudy played it from (listenSources), if known.
	Src string `json:"src,omitempty"`
	// Told says NetEase was told of this play of Cloudy's, in a way it
	// keeps.
	Told bool `json:"n,omitempty"`
}

func (e *listenEntry) at() time.Time { return time.UnixMilli(e.At) }

// listenState is the signed-in account's ledger, and NetEase's figures of
// all their listening.
type listenState struct {
	uid    int64
	loaded bool
	plays  []listenEntry // all of them, the earliest first
	// since is when Cloudy began keeping the account's plays, Unix ms.
	// Earlier plays can still contribute, but coverage is uncertain.
	since int64
	gen   int // changes with every play kept, for what is worked out from them

	syncAt  time.Time // when NetEase's play record was last asked for
	syncing bool
	ticking bool // a sync every listenSyncEvery is set up

	// src is where the queue playing came from, and srcGen the player's
	// queue it is of.
	src    string
	srcGen int

	// NetEase's own: the all-time ranking and the listening total.
	all        []netease.Ranked
	total      netease.ListenTotal
	allAt      time.Time
	allLoading bool

	// NetEase's figures of the weeks, by week start (listen_netease.go).
	netWeeks   map[int64]netWeek
	netLoading bool

	reports map[int64]*weekReport // worked out, by week start, for gen
	repGen  int
}

const (
	// listenAfter is how long a song is heard before it counts, as NetEase
	// counts it.
	listenAfter = 30 * time.Second
	// listenSyncEvery is how often other devices' plays are filled in while
	// Cloudy runs.
	listenSyncEvery = 20 * time.Minute
	// listenSame is how close a play NetEase lists comes to one Cloudy kept
	// of the same song for both to be the one: Cloudy's own, told to it.
	listenSame = 15 * time.Minute
)

// weekStartOf is the Sunday, Beijing's midnight, of the week t is in: the
// week of NetEase's 听歌足迹.
func weekStartOf(t time.Time) time.Time {
	b := t.In(beijing)
	y, m, d := b.Date()
	return time.Date(y, m, d-int(b.Weekday()), 0, 0, 0, 0, beijing)
}

// dayStartOf is Beijing's midnight starting the day t is in.
func dayStartOf(t time.Time) time.Time {
	y, m, d := t.In(beijing).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, beijing)
}

// listenDir is where the accounts' ledgers are kept; tests replace it.
var listenDir = func() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "listening"), nil
}

// listenAccount is whose ledger the plays go in: the signed-in account's,
// or nobody's (0).
func (a *app) listenAccount() int64 {
	if a.profile == nil {
		return 0
	}
	return a.profile.UserID
}

// ledger is the signed-in account's plays, read from disk the first time.
func (a *app) ledger() *listenState {
	l := &a.listen
	uid := a.listenAccount()
	if l.loaded && l.uid == uid {
		return l
	}
	src, srcGen, ticking, was := l.src, l.srcGen, l.ticking, l.uid
	*l = listenState{uid: uid, loaded: true, src: src, srcGen: srcGen, ticking: ticking}
	plays, since := readLedger(uid)
	ledgerNote(uid, "load (account was %d): %s", was, weekSummary(plays, time.Now()))
	if since == 0 {
		// Keep the weeks already on disk. Their plays may predate full
		// coverage, so start coverage at repair time when the date is lost.
		// history.json is shared and cannot identify whose plays it kept.
		since = time.Now().UnixMilli()
		writeLedgerMeta(uid, since)
	}
	l.plays, l.since = plays, since
	l.netWeeks = readNetWeeks(uid)
	l.gen++
	return l
}

// readLedger reads an account's plays, the earliest first, and when the
// ledger began, 0 if there is no valid metadata.
func readLedger(uid int64) ([]listenEntry, int64) {
	dir, err := listenDir()
	if err != nil {
		return nil, 0
	}
	dir = filepath.Join(dir, strconv.FormatInt(uid, 10))
	var meta struct {
		Since int64 `json:"since"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, "meta.json")); err == nil {
		if err := json.Unmarshal(b, &meta); err != nil || meta.Since < 0 {
			meta.Since = 0
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "week-*.json"))
	var plays []listenEntry
	have := map[playID]bool{}
	var old []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var week []listenEntry
		if json.Unmarshal(b, &week) != nil {
			continue
		}
		// A file of the weeks before Sunday began them, or one an older
		// Cloudy on the same data wrote since: its plays go into the weeks
		// they are in now.
		if !isWeekFile(filepath.Base(f)) {
			old = append(old, f)
		}
		for i := range week {
			if id := idOf(&week[i]); !have[id] {
				have[id] = true
				plays = append(plays, week[i])
			}
		}
	}
	sortPlays(plays)
	if len(old) > 0 {
		moveWeeks(uid, dir, plays, old)
	}
	return plays, meta.Since
}

// isWeekFile reports whether name is the file of a week as weeks are now:
// one starting on a Sunday.
func isWeekFile(name string) bool {
	day, err := time.ParseInLocation("2006-01-02", strings.TrimSuffix(strings.TrimPrefix(name, "week-"), ".json"), beijing)
	return err == nil && day.Weekday() == time.Sunday
}

// moveWeeks writes plays into the files of the weeks they are in, then
// takes away the old files, of weeks that began on another day. A week
// that fails to write keeps the old files, to try again the next time.
func moveWeeks(uid int64, dir string, plays []listenEntry, old []string) {
	byWeek := map[time.Time][]listenEntry{}
	for i := range plays {
		w := weekStartOf(plays[i].at())
		byWeek[w] = append(byWeek[w], plays[i])
	}
	for w, week := range byWeek {
		b, err := json.Marshal(week)
		if err == nil {
			err = writeFileAtomic(filepath.Join(dir, weekFile(w)), b, 0o600)
		}
		if err != nil {
			log.Printf("listening: moving the weeks to Sunday: %v", err)
			return
		}
	}
	for _, f := range old {
		os.Remove(f)
	}
	ledgerNote(uid, "weeks now begin on Sunday: %d plays moved out of %d files", len(plays), len(old))
}

func sortPlays(plays []listenEntry) {
	slices.SortStableFunc(plays, func(x, y listenEntry) int {
		switch {
		case x.At < y.At:
			return -1
		case x.At > y.At:
			return 1
		}
		return 0
	})
}

// countsAsSong reports whether t is a song the ledger keeps: not a
// podcast's episode.
func countsAsSong(t *netease.Track) bool {
	return t.ProgramID == 0 && (t.ID > 0 || t.LocalPath != "")
}

// keptTrack is t as the ledger keeps it, without what changes or is long.
func keptTrack(t netease.Track) netease.Track {
	t.Privilege, t.Reason, t.Description = nil, "", ""
	return t
}

func weekFile(start time.Time) string {
	return "week-" + start.Format("2006-01-02") + ".json"
}

// weeksOf is the weeks plays are in.
func weeksOf(plays []listenEntry) map[int64]bool {
	weeks := map[int64]bool{}
	for i := range plays {
		weeks[weekStartOf(plays[i].at()).Unix()] = true
	}
	return weeks
}

// ledgerWrites keeps each file to the latest version written, writes
// running off the main thread.
var ledgerWrites struct {
	sync.Mutex
	gen  int64
	last map[string]int64
	// pending counts the writes not done yet, for tests to wait on.
	pending sync.WaitGroup
}

// writeLedgerWeeks writes the weeks of plays named, off the main thread.
func writeLedgerWeeks(uid int64, plays []listenEntry, weeks map[int64]bool) {
	dir, err := listenDir()
	if err != nil {
		return
	}
	dir = filepath.Join(dir, strconv.FormatInt(uid, 10))
	byWeek := map[int64][]listenEntry{}
	for i := range plays {
		w := weekStartOf(plays[i].at()).Unix()
		if weeks[w] {
			byWeek[w] = append(byWeek[w], plays[i])
		}
	}
	for w := range weeks {
		b, err := json.Marshal(byWeek[w])
		if err != nil {
			continue
		}
		path := filepath.Join(dir, weekFile(time.Unix(w, 0).In(beijing)))
		ledgerWrites.Lock()
		ledgerWrites.gen++
		gen := ledgerWrites.gen
		ledgerWrites.Unlock()
		ledgerWrites.pending.Add(1)
		go func() {
			defer ledgerWrites.pending.Done()
			w := &ledgerWrites
			w.Lock()
			defer w.Unlock()
			if w.last == nil {
				w.last = map[string]int64{}
			}
			if gen <= w.last[path] {
				return
			}
			if err := writeFileAtomic(path, b, 0o600); err != nil {
				log.Printf("listening: %v", err)
				return
			}
			w.last[path] = gen
		}()
	}
}

func writeLedgerMeta(uid int64, since int64) {
	dir, err := listenDir()
	if err != nil {
		return
	}
	b, _ := json.Marshal(map[string]int64{"since": since})
	if err := writeFileAtomic(filepath.Join(dir, strconv.FormatInt(uid, 10), "meta.json"), b, 0o600); err != nil {
		log.Printf("listening: %v", err)
	}
}

// keepPlay adds a play to the ledger, and writes its week.
func (a *app) keepPlay(e listenEntry) {
	l := a.ledger()
	l.plays = append(l.plays, e)
	if n := len(l.plays); n > 1 && l.plays[n-2].At > e.At {
		sortPlays(l.plays)
	}
	l.gen++
	a.saveLedgerWeeks(map[int64]bool{weekStartOf(e.at()).Unix(): true}, nil)
}

// playID tells plays apart: the same song, started at the same moment, on
// the same device, is the one play.
type playID struct {
	song string
	at   int64
	dev  string
}

func idOf(e *listenEntry) playID { return playID{playKey(&e.Track), e.At, e.Dev} }

// saveLedgerWeeks writes the weeks named of the signed-in account's ledger.
// What a week's file holds that the ledger has not, another copy of Cloudy
// on the same data wrote it: it comes into the ledger first, so that no
// write takes a play off the disk, but those of dropped, which the ledger
// let go of on purpose.
func (a *app) saveLedgerWeeks(weeks map[int64]bool, dropped map[playID]bool) {
	l := a.ledger()
	if lost := missingFromWeeks(l.uid, l.plays, weeks, dropped); len(lost) > 0 {
		ledgerNote(l.uid, "week files held %d plays the ledger had not; kept", len(lost))
		l.plays = append(l.plays, lost...)
		sortPlays(l.plays)
		l.gen++
	}
	writeLedgerWeeks(l.uid, l.plays, weeks)
	for w := range weeks {
		ledgerNote(l.uid, "write: %s", weekSummary(l.plays, time.Unix(w, 0)))
	}
}

// missingFromWeeks is the plays the files of weeks hold that plays has not,
// leaving out those of dropped.
func missingFromWeeks(uid int64, plays []listenEntry, weeks map[int64]bool, dropped map[playID]bool) []listenEntry {
	dir, err := listenDir()
	if err != nil {
		return nil
	}
	dir = filepath.Join(dir, strconv.FormatInt(uid, 10))
	have := map[playID]bool{}
	for id := range dropped {
		have[id] = true
	}
	for i := range plays {
		have[idOf(&plays[i])] = true
	}
	var out []listenEntry
	for w := range weeks {
		b, err := os.ReadFile(filepath.Join(dir, weekFile(time.Unix(w, 0).In(beijing))))
		if err != nil {
			continue
		}
		var week []listenEntry
		if json.Unmarshal(b, &week) != nil {
			continue
		}
		for i := range week {
			if id := idOf(&week[i]); !have[id] {
				have[id] = true
				out = append(out, week[i])
			}
		}
	}
	return out
}

// weekSummary says how many plays the ledger has, and how many and how
// long in the week at is in, for ledger.log.
func weekSummary(plays []listenEntry, at time.Time) string {
	start := weekStartOf(at)
	week := weekPlays(plays, start, start.AddDate(0, 0, 7))
	secs := 0
	for i := range week {
		secs += week[i].Secs
	}
	return fmt.Sprintf("%d plays; week %s: %d plays, %d s", len(plays), start.Format("01-02"), len(week), secs)
}

// ledgerLogMax is how long ledger.log grows before it starts again.
const ledgerLogMax = 256 << 10

// ledgerNote adds a line to the account's ledger.log: when the ledger was
// read and written, and how much this week held each time, so that a week
// that shrinks shows how.
func ledgerNote(uid int64, format string, args ...any) {
	dir, err := listenDir()
	if err != nil || uid == 0 {
		return
	}
	path := filepath.Join(dir, strconv.FormatInt(uid, 10), "ledger.log")
	line := time.Now().Format("2006-01-02 15:04:05 ") + fmt.Sprintf(format, args...) + "\n"
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if fi, err := os.Stat(path); err == nil && fi.Size() > ledgerLogMax {
		flags |= os.O_TRUNC
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return
	}
	f.WriteString(line)
	f.Close()
}

// keepListened keeps a song played in Cloudy, once heard long enough.
func (a *app) keepListened(t netease.Track, played time.Duration, ended, told bool, now time.Time) {
	if !countsAsSong(&t) || (!ended && played < listenAfter) {
		return
	}
	secs := int(played.Seconds())
	if ended && t.Duration > 0 {
		secs = int(t.Duration / 1000)
	}
	a.keepPlay(listenEntry{Track: keptTrack(t), At: now.Add(-time.Duration(secs) * time.Second).UnixMilli(), Secs: secs, Src: a.listen.src, Told: told})
}

// Where the queue playing came from, as the ledger keeps it, and what the
// report calls it.
var listenSources = map[string]string{
	"fm":       "私人 FM",
	"heart":    "心动模式",
	"style":    "风格推荐",
	"daily":    "每日推荐",
	"playlist": "歌单",
	"liked":    "我喜欢",
	"album":    "专辑",
	"artist":   "歌手页",
	"search":   "搜索",
	"local":    "本地与云盘",
	"recent":   "最近播放",
	"week":     "听歌周报",
	"home":     "首页",
	"other":    "其他",
}

// noteQueueSource notes where a queue that just took the place of
// another came from: the radio it is, or the page it was played on.
func (a *app) noteQueueSource() {
	if a.pl == nil {
		return
	}
	gen := a.pl.RadioGeneration()
	l := &a.listen
	if gen == l.srcGen && l.src != "" {
		return
	}
	l.srcGen = gen
	l.src = a.queueSource()
}

func (a *app) queueSource() string {
	switch r := a.pl.Radio(); {
	case strings.HasPrefix(r, "fm:"):
		return "fm"
	case r == heartRadio:
		return "heart"
	case isRoam(r):
		return "style"
	case r != "":
		return "other"
	}
	if len(a.daily) > 0 && a.queueIs(a.daily) {
		return "daily"
	}
	switch a.route.page {
	case pageDaily, pageHistoryDaily:
		return "daily"
	case pagePlaylist:
		if pl := a.playlists[a.route.id]; pl != nil && pl.SpecialType == 5 {
			return "liked"
		}
		return "playlist"
	case pageAlbum:
		return "album"
	case pageArtist:
		return "artist"
	case pageSearch:
		return "search"
	case pageDownloads, pageLocal, pageCloud:
		return "local"
	case pageRecent:
		return "recent"
	case pageWeek:
		return "week"
	case pageStyle:
		return "style"
	case pageHome:
		return "home"
	}
	return "other"
}

// recentPlaysFor is NetEase's recent plays, asked for in a sync when its
// full play record cannot be had; tests replace it.
var recentPlaysFor = func() ([]netease.Play, error) { return netease.RecentPlays(1000) }

// listensFor is a page of NetEase's full play record; tests replace it.
var listensFor = netease.Listens

const (
	// listensPage is how many plays a page of NetEase's play record asks
	// for, and listensPages how many pages a sync goes back at most: the
	// record keeps about three months, some two thousand plays.
	listensPage  = 100
	listensPages = 60
	// listensOverlap is how far back of the latest play already filled in
	// a sync reads again, for the plays NetEase shows late.
	listensOverlap = 24 * time.Hour
)

// fetchListens reads NetEase's play record back from the latest play to
// the first older than since (all of it for 0).
func fetchListens(since time.Time) ([]netease.Listen, error) {
	var out []netease.Listen
	cursor := ""
	for range listensPages {
		page, next, err := listensFor(cursor, listensPage)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == "" || next == cursor || len(page) == 0 || page[len(page)-1].At.Before(since) {
			break
		}
		cursor = next
	}
	return out, nil
}

// syncListening fills in the plays of the listener's other devices from
// NetEase's full play record: at once if now, else if the last was a while
// ago. It goes on every listenSyncEvery while Cloudy runs.
func (a *app) syncListening(now bool) {
	if a.profile == nil {
		return
	}
	l := a.ledger()
	if l.syncing || (!now && time.Since(l.syncAt) < listenSyncEvery) {
		return
	}
	if !l.ticking && a.win != nil {
		l.ticking = true
		var tick func()
		tick = func() {
			time.AfterFunc(listenSyncEvery, func() {
				a.post(func() { a.syncListening(false) })
				tick()
			})
		}
		tick()
	}
	l.syncing, l.syncAt = true, time.Now()
	uid, gen := l.uid, a.accountGen
	since := time.Time{}
	if at := latestListen(l.plays); at > 0 {
		since = time.UnixMilli(at).Add(-listensOverlap)
	}
	go func() {
		listens, err := fetchListens(since)
		var recent []netease.Play
		if err != nil {
			log.Printf("listening: play record: %v", err)
			recent, err = recentPlaysFor()
		}
		a.post(func() {
			l := &a.listen
			if gen != a.accountGen || l.uid != uid {
				return
			}
			l.syncing = false
			switch {
			case err != nil:
				log.Printf("listening: recent plays: %v", err)
			case listens != nil:
				a.mergeListens(listens)
			default:
				a.mergeRecent(recent)
			}
		})
	}()
}

// latestListen is when the latest play filled in from NetEase's play
// record was, Unix ms, or 0.
func latestListen(plays []listenEntry) int64 {
	for i := len(plays) - 1; i >= 0; i-- {
		if plays[i].DevID != "" {
			return plays[i].At
		}
	}
	return 0
}

// mergeListens makes the ledger's plays of other devices NetEase's play
// record, over the time listens (the latest first, read back without a
// gap) covers: those it has not, filled in before from its recent plays
// or since taken off it, go; those it has come in. Cloudy's own stay, and
// so do plays older than listens.
func (a *app) mergeListens(listens []netease.Listen) {
	l := a.ledger()
	if len(listens) == 0 {
		return
	}
	from := listens[len(listens)-1].At.UnixMilli()
	added := newListens(l.plays, listens)
	keep := map[playID]bool{}
	for i := range added {
		keep[idOf(&added[i])] = true
	}
	for _, r := range listens {
		if r.Effective {
			keep[playID{playKey(&r.Track), r.At.UnixMilli(), listenDev(r)}] = true
		}
	}
	var dropped []listenEntry
	plays := l.plays[:0:0]
	for _, p := range l.plays {
		if p.Dev != "" && p.At > from && !keep[idOf(&p)] {
			dropped = append(dropped, p)
			continue
		}
		plays = append(plays, p)
	}
	if len(added) == 0 && len(dropped) == 0 {
		return
	}
	l.plays = append(plays, added...)
	sortPlays(l.plays)
	l.gen++
	gone := map[playID]bool{}
	for i := range dropped {
		gone[idOf(&dropped[i])] = true
	}
	weeks := weeksOf(added)
	for w := range weeksOf(dropped) {
		weeks[w] = true
	}
	if len(dropped) > 0 {
		ledgerNote(l.uid, "play record: %d plays in, %d filled in before taken out", len(added), len(dropped))
	}
	a.saveLedgerWeeks(weeks, gone)
}

// listenDev is what the ledger calls the device of a play of NetEase's
// play record.
func listenDev(r netease.Listen) string {
	if r.Kind == "" {
		return "other"
	}
	return r.Kind
}

// newListens is the plays of listens the ledger should have that plays has
// not: songs heard 30 seconds or more, on another device than Cloudy.
func newListens(plays []listenEntry, listens []netease.Listen) []listenEntry {
	seen := map[playID]bool{}
	ours := map[int64][]listenEntry{}
	for _, p := range plays {
		if p.Dev != "" {
			seen[idOf(&p)] = true
		} else {
			ours[p.Track.ID] = append(ours[p.Track.ID], p)
		}
	}
	var out []listenEntry
	for _, r := range listens {
		t := r.Track
		if !r.Effective || !countsAsSong(&t) || t.ID <= 0 {
			continue
		}
		e := listenEntry{Track: keptTrack(t), At: r.At.UnixMilli(), Secs: int(t.Duration / 1000), Dev: listenDev(r), DevID: r.DeviceID}
		id := idOf(&e)
		if seen[id] || isOurs(ours[t.ID], e.At) {
			continue
		}
		seen[id] = true
		out = append(out, e)
	}
	return out
}

// isOurs reports whether NetEase's play of a song at at is one of ours,
// the plays Cloudy kept of it, that Cloudy told NetEase of.
func isOurs(ours []listenEntry, at int64) bool {
	for _, o := range ours {
		end := o.At + int64(o.Secs)*1000
		if at >= o.At-int64(time.Minute/time.Millisecond) && at <= end+int64(listenSame/time.Millisecond) {
			return true
		}
	}
	return false
}

// mergeRecent adds the plays recent lists that the ledger has not.
func (a *app) mergeRecent(recent []netease.Play) {
	l := a.ledger()
	added := newPlays(l.plays, recent)
	if len(added) == 0 {
		return
	}
	l.plays = append(l.plays, added...)
	sortPlays(l.plays)
	l.gen++
	a.saveLedgerWeeks(weeksOf(added), nil)
}

// newPlays is the plays recent lists that are not in plays yet: neither
// filled in before, nor Cloudy's own, which it told NetEase of.
func newPlays(plays []listenEntry, recent []netease.Play) []listenEntry {
	type key struct{ id, at int64 }
	seen := map[key]bool{}
	ours := map[int64][]listenEntry{}
	for _, p := range plays {
		if p.Dev != "" {
			seen[key{p.Track.ID, p.At}] = true
		} else {
			ours[p.Track.ID] = append(ours[p.Track.ID], p)
		}
	}
	var out []listenEntry
	for _, r := range recent {
		t := r.Track
		if !countsAsSong(&t) || t.ID <= 0 {
			continue
		}
		at := r.At.UnixMilli()
		if seen[key{t.ID, at}] {
			continue
		}
		if isOurs(ours[t.ID], at) {
			continue
		}
		dev := strings.ToLower(r.Device)
		if dev == "" {
			dev = "other"
		}
		seen[key{t.ID, at}] = true
		out = append(out, listenEntry{Track: keptTrack(t), At: at, Secs: int(t.Duration / 1000), Dev: dev})
	}
	return out
}

// Tests replace NetEase's figures of all the listener's listening.
var (
	allRanking   = netease.AllRanking
	listenTotals = netease.Listened
)

// loadAllListening asks NetEase for the all-time ranking and the listening
// total, unless asked a little while ago.
func (a *app) loadAllListening() {
	l := a.ledger()
	if a.profile == nil || l.allLoading || time.Since(l.allAt) < 10*time.Minute {
		return
	}
	l.allLoading = true
	uid, gen := a.profile.UserID, a.accountGen
	go func() {
		all, err := allRanking(uid)
		total, _ := listenTotals(uid)
		a.post(func() {
			l := &a.listen
			if gen != a.accountGen || l.uid != uid {
				return
			}
			l.allLoading = false
			if err != nil {
				return
			}
			l.all, l.total, l.allAt = all, total, time.Now()
		})
	}()
}
