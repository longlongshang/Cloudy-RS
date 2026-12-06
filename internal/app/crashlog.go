package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/egoist/mygo"
)

// The crash log, crash.log in the user data directory, keeps what Go
// prints as the app dies: a panic, a fatal error, a signal in native
// code, with every goroutine's stack. Without it a crash leaves nothing
// a listener can send in, as the app has no console to print to (#374).
//
// Each run writes, from its start, to crash.current, under a line naming
// the version, the system and when it started; the runtime adds to it
// only as the app dies. The next run finds more than that line there and
// moves it to the end of crash.log, which so holds the crashes alone.

const (
	crashName    = "crash.log"
	crashCurrent = "crash.current"
	crashMax     = 1 << 20 // bytes; past it the log moves to crash.log.1
)

// startCrashLog sends what the runtime prints as the app dies to
// crash.current in the user data directory, after keeping what the last
// run left there. Call it once the app holds the single-instance lock: a
// second instance would empty the file of the one running.
func startCrashLog() {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return
	}
	f := openCrashLog(dir, crashHeader(mygo.App.Version(), time.Now()))
	if f == nil {
		return
	}
	// The file stays open to the end: the runtime writes to it as the app
	// dies.
	debug.SetCrashOutput(f, debug.CrashOptions{})
	f.Close() // SetCrashOutput holds its own copy of the descriptor
}

// crashHeader is the line a run's crash.current starts with.
func crashHeader(version string, now time.Time) string {
	return fmt.Sprintf("=== Cloudy %s, %s/%s, started %s\n", version, runtime.GOOS, runtime.GOARCH, now.Format("2006-01-02 15:04:05 -0700"))
}

// openCrashLog moves to crash.log what the last run added to
// crash.current past its header, and starts crash.current again with
// header, returning it open to add to; nil if it cannot.
func openCrashLog(dir, header string) *os.File {
	os.MkdirAll(dir, 0o700)
	cur := filepath.Join(dir, crashCurrent)
	keepLastCrash(dir, cur)
	f, err := os.OpenFile(cur, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil
	}
	if _, err := f.WriteString(header); err != nil {
		f.Close()
		return nil
	}
	return f
}

// keepLastCrash adds the last run's crash.current to crash.log if the run
// crashed: if the runtime wrote past the header line.
func keepLastCrash(dir, cur string) {
	last, err := os.ReadFile(cur)
	if err != nil || !crashed(last) {
		return
	}
	path := filepath.Join(dir, crashName)
	if st, err := os.Stat(path); err == nil && st.Size()+int64(len(last)) > crashMax {
		// Windows renames onto no file that exists.
		os.Remove(path + ".1")
		os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	io.WriteString(f, string(last))
	if last[len(last)-1] != '\n' {
		io.WriteString(f, "\n")
	}
	io.WriteString(f, "\n")
}

// crashed reports whether a run's crash.current holds more than its
// header line.
func crashed(b []byte) bool {
	for i, c := range b {
		if c == '\n' {
			return len(b) > i+1
		}
	}
	return false
}
