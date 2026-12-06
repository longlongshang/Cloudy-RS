package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// TestCrashLogKeepsOnlyCrashes: a run that ends well leaves its header
// alone in crash.current, which the next run drops; one that crashes has
// its header and the runtime's report moved to crash.log.
func TestCrashLogKeepsOnlyCrashes(t *testing.T) {
	dir := t.TempDir()
	h1 := crashHeader("1.0.0", time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC))
	f := openCrashLog(dir, h1)
	if f == nil {
		t.Fatal("openCrashLog returned nil")
	}
	f.Close()

	// The first run ended well: nothing goes to crash.log.
	h2 := crashHeader("1.0.0", time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC))
	f = openCrashLog(dir, h2)
	f.WriteString("panic: boom\n\ngoroutine 1 [running]:\nmain.main()")
	f.Close()
	if _, err := os.Stat(filepath.Join(dir, crashName)); !os.IsNotExist(err) {
		t.Fatalf("crash.log after a run that ended well: %v", err)
	}

	// The second crashed: the third keeps it.
	f = openCrashLog(dir, crashHeader("1.0.1", time.Now()))
	f.Close()
	got, err := os.ReadFile(filepath.Join(dir, crashName))
	if err != nil {
		t.Fatal(err)
	}
	want := h2 + "panic: boom\n\ngoroutine 1 [running]:\nmain.main()\n\n"
	if string(got) != want {
		t.Fatalf("crash.log =\n%q\nwant\n%q", got, want)
	}
	cur, _ := os.ReadFile(filepath.Join(dir, crashCurrent))
	if !strings.HasPrefix(string(cur), "=== Cloudy 1.0.1,") || crashed(cur) {
		t.Fatalf("crash.current = %q, want the new run's header alone", cur)
	}
}

// TestCrashLogRotates moves a crash.log grown past crashMax aside.
func TestCrashLogRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, crashName)
	os.WriteFile(path, make([]byte, crashMax), 0o600)
	os.WriteFile(filepath.Join(dir, crashCurrent), []byte("=== header\npanic: x\n"), 0o600)
	openCrashLog(dir, "=== next\n").Close()
	if st, err := os.Stat(path + ".1"); err != nil || st.Size() != crashMax {
		t.Fatalf("crash.log.1: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "=== header\npanic: x\n\n" {
		t.Fatalf("crash.log = %q", got)
	}
}

// TestCrashLogCatchesAPanic crashes a process for real: what the runtime
// prints as it dies reaches crash.current, and the next start keeps it.
func TestCrashLogCatchesAPanic(t *testing.T) {
	if dir := os.Getenv("CLOUDY_CRASH_DIR"); dir != "" {
		f := openCrashLog(dir, crashHeader("test", time.Now()))
		debug.SetCrashOutput(f, debug.CrashOptions{})
		f.Close()
		panic("crash log test")
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashLogCatchesAPanic$")
	cmd.Env = append(os.Environ(), "CLOUDY_CRASH_DIR="+dir)
	if err := cmd.Run(); err == nil {
		t.Fatal("the crashing process exited well")
	}
	openCrashLog(dir, "=== next\n").Close()
	got, err := os.ReadFile(filepath.Join(dir, crashName))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"=== Cloudy test,", "panic: crash log test", "goroutine "} {
		if !strings.Contains(string(got), s) {
			t.Fatalf("crash.log lacks %q:\n%s", s, got)
		}
	}
}
