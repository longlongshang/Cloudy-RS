package app

import (
	"errors"
	"log"
	"sync"
	"time"

	"netease-music-mygo/internal/netease"
)

// scrobble tells NetEase of a song played through the web log; tests
// replace it.
var scrobble = netease.Scrobble

// scrobbleStart and scrobbleEnd tell NetEase a song started and ended
// through the desktop client's log files; tests replace them.
var (
	scrobbleStart = netease.ScrobbleStart
	scrobbleEnd   = netease.ScrobbleEnd
)

// scrobbleAfter is how long a song is listened to before it counts, as a
// skip a few seconds in should not. Only the web log keeps to it: the
// desktop client logs every play, and NetEase marks the short ones.
const scrobbleAfter = 30 * time.Second

// scrobbleWorks says whether NetEase counts the plays told it, so whether
// the setting shows. The web player's log counted none of them (tried on
// 2026-11-07); the macOS client's, which netease.Scrobble now sends, is
// what other clients found NetEase counts. Turned back off, the setting
// hides and nothing is sent.
var scrobbleWorks = true

// scrobbleNCBL says whether plays go as the desktop client's log files
// (netease.ScrobbleStart and End) rather than the web log.
func scrobbleNCBL() bool { return netease.ScrobbleWay == "ncbl" }

// scrobbleOrder sends the logs one at a time, in the order played: a song
// skipped at once has its start told before its end.
var scrobbleOrder = sync.OnceValue(func() chan func() {
	c := make(chan func(), 64)
	go func() {
		for f := range c {
			f()
		}
	}()
	return c
})

// scrobbleSend queues f, or drops it if many wait, as when NetEase hangs.
func scrobbleSend(f func()) {
	select {
	case scrobbleOrder() <- f:
	default:
		log.Print("scrobble: queue full, dropped")
	}
}

func (a *app) scrobbling(t *netease.Track) bool {
	return scrobbleWorks && a.settings.Scrobble && a.profile != nil && t != nil && t.ID > 0 && t.ProgramID == 0
}

func scrobblePlayOf(t netease.Track, level string) netease.ScrobblePlay {
	return netease.ScrobblePlay{
		ID:       t.ID,
		Duration: time.Duration(t.Duration) * time.Millisecond,
		Level:    level,
		Fee:      t.Fee,
	}
}

// scrobbleStarted tells NetEase, once a song plays, that it started: as
// the player changes, so once per load of a song.
func (a *app) scrobbleStarted() {
	if a.pl == nil || !scrobbleNCBL() {
		return
	}
	t := a.pl.Current()
	if !a.pl.Playing() || !a.scrobbling(t) || a.scrobbleStart.ID == t.ID {
		return
	}
	level := ""
	if st := a.pl.Stream(); st != nil {
		level = st.Level
	}
	p := scrobblePlayOf(*t, level)
	a.scrobbleStart = p
	scrobbleSend(func() {
		if err := scrobbleStart(p); err != nil && !errors.Is(err, netease.ErrNotSignedIn) {
			log.Printf("scrobble start %d: %v", p.ID, err)
		}
	})
}

// listened tells NetEase that the listener played t for played, if they
// asked for their plays to count there: a NetEase song, signed in. As the
// desktop client, the end of every song whose start was told; as the web
// log, one heard to its end or for half a minute at least. It reports
// whether the play is on its way to NetEase as one it keeps: only the
// desktop client's are, the web log's being dropped within a day.
func (a *app) listened(t netease.Track, played time.Duration, ended bool) (told bool) {
	started := a.scrobbleStart
	a.scrobbleStart = netease.ScrobblePlay{}
	if !a.scrobbling(&t) {
		return false
	}
	seconds := int(played.Seconds())
	if ended && t.Duration > 0 {
		seconds = int(t.Duration / 1000)
	}
	if scrobbleNCBL() {
		if started.ID != t.ID {
			// Its start went untold: turned on, or signed in, as it played.
			return false
		}
		account := a.accountGen
		scrobbleSend(func() {
			if err := scrobbleEnd(started, seconds, ended); err != nil {
				if !errors.Is(err, netease.ErrNotSignedIn) {
					log.Printf("scrobble end %d: %v", t.ID, err)
				}
				a.post(func() {
					if account == a.accountGen {
						a.untold(t.ID)
					}
				})
			}
		})
		return true
	}
	if !ended && played < scrobbleAfter {
		return false
	}
	go func() {
		// Whether NetEase counted it cannot be known here: it answers
		// success either way, and shows plays minutes later.
		if err := scrobble(t.ID, 0, seconds); err != nil && !errors.Is(err, netease.ErrNotSignedIn) {
			log.Printf("scrobble %d: %v", t.ID, err)
		}
	}()
	return false
}
