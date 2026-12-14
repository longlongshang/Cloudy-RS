package app

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"netease-music-mygo/internal/netease"
)

// How long a week was listened to, and each of its days, are NetEase's
// 听歌足迹 figures where they are whole: when every song Cloudy played that
// week was told to NetEase. A week with plays it was not told of (the
// setting off, offline, a file of this computer, an older Cloudy) keeps to
// the ledger, which has them all.

// weekMinutes asks NetEase for a week's figures; tests replace it.
var weekMinutes = netease.WeekMinutes

// netWeek is NetEase's figures of a week.
type netWeek struct {
	Days [7]int    `json:"days"` // minutes, Sunday first
	OK   bool      `json:"ok"`
	at   time.Time // when last asked for, in this run
}

const (
	// netWeekEvery is how often the running week's figures are asked for
	// again, and netPastEvery a finished week's.
	netWeekEvery = 5 * time.Minute
	netPastEvery = 6 * time.Hour
)

// allTold reports whether NetEase was told of every play Cloudy kept of the
// week itself.
func allTold(plays []listenEntry) bool {
	for i := range plays {
		if plays[i].Dev == "" && !plays[i].Told {
			return false
		}
	}
	return true
}

// weekHeard is how long r's week was listened to, in seconds, all told and
// each day, and whether these are NetEase's figures. It asks NetEase for
// them if need be, showing the ledger's until they come.
func (a *app) weekHeard(r *weekReport) (secs int, days [7]int, fromNetEase bool) {
	if a.profile == nil || !allTold(r.plays) {
		return r.secs, r.days, false
	}
	a.loadNetWeek(r.start)
	w := a.ledger().netWeeks[r.start.Unix()]
	if !w.OK {
		return r.secs, r.days, false
	}
	for i, m := range w.Days {
		days[i] = m * 60
		secs += m * 60
	}
	return secs, days, true
}

// loadNetWeek asks NetEase for the week from start, unless asked a while
// ago; one week at a time, the rest when the page is drawn again.
func (a *app) loadNetWeek(start time.Time) {
	l := a.ledger()
	current := start.Equal(weekStartOf(time.Now()))
	every := netPastEvery
	if current {
		every = netWeekEvery
	}
	if l.netLoading || time.Since(l.netWeeks[start.Unix()].at) < every {
		return
	}
	l.netLoading = true
	uid, gen := l.uid, a.accountGen
	go func() {
		days, ok, err := weekMinutes(start, current)
		a.post(func() {
			if gen == a.accountGen && a.listen.uid == uid {
				a.gotNetWeek(start, days, ok, err)
			}
		})
	}()
}

// gotNetWeek keeps what NetEase answered of the week from start. A failure,
// or a report without figures, leaves the ones had before.
func (a *app) gotNetWeek(start time.Time, days [7]int, ok bool, err error) {
	l := a.ledger()
	l.netLoading = false
	w := l.netWeeks[start.Unix()]
	w.at = time.Now()
	if err != nil {
		log.Printf("listening: week figures: %v", err)
	} else if ok {
		w.Days, w.OK = days, true
	}
	if l.netWeeks == nil {
		l.netWeeks = map[int64]netWeek{}
	}
	l.netWeeks[start.Unix()] = w
	if err == nil && ok {
		writeNetWeeks(l.uid, l.netWeeks)
	}
}

func netWeeksFile(uid int64) (string, error) {
	dir, err := listenDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, strconv.FormatInt(uid, 10), "netease.json"), nil
}

// readNetWeeks is the figures kept from before, so a page opens with them.
func readNetWeeks(uid int64) map[int64]netWeek {
	weeks := map[int64]netWeek{}
	if path, err := netWeeksFile(uid); err == nil {
		if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &weeks) != nil {
			weeks = map[int64]netWeek{}
		}
	}
	return weeks
}

func writeNetWeeks(uid int64, weeks map[int64]netWeek) {
	path, err := netWeeksFile(uid)
	if err != nil {
		return
	}
	b, err := json.Marshal(weeks)
	if err == nil {
		err = writeFileAtomic(path, b, 0o600)
	}
	if err != nil {
		log.Printf("listening: %v", err)
	}
}

// untold takes back that NetEase was told of Cloudy's latest play of the
// song, when telling it failed.
func (a *app) untold(song int64) {
	l := a.ledger()
	for i := len(l.plays) - 1; i >= 0; i-- {
		if p := &l.plays[i]; p.Dev == "" && p.Track.ID == song {
			if p.Told {
				p.Told = false
				l.gen++
				a.saveLedgerWeeks(map[int64]bool{weekStartOf(p.at()).Unix(): true}, nil)
			}
			return
		}
	}
}
