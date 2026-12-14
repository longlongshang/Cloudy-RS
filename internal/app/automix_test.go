package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/automix"
)

type fakeFinder struct{ closed bool }

func (f *fakeFinder) Beats(context.Context, []float32) (automix.Grid, error) {
	return automix.Grid{}, nil
}
func (f *fakeFinder) Close() { f.closed = true }

// automixTestApp is an app whose models are installed or not, a finder
// standing in for the helper.
func automixTestApp(t *testing.T, installed bool) (*app, *[]*fakeFinder) {
	oldAvail, oldInst, oldNew, oldRm, oldRt := automixAvailable, automixInstalled, newBeatFinder, removeAutomix, removeRuntime
	t.Cleanup(func() {
		automixAvailable, automixInstalled, newBeatFinder, removeAutomix, removeRuntime = oldAvail, oldInst, oldNew, oldRm, oldRt
	})
	automixAvailable = func() bool { return true }
	automixInstalled = func(string) bool { return installed }
	var made []*fakeFinder
	newBeatFinder = func(string) (beatFinder, error) {
		f := &fakeFinder{}
		made = append(made, f)
		return f, nil
	}
	a := newTestApp()
	a.settings = defaultSettings()
	return a, &made
}

// The player has the models while smart transitions are on, they are
// installed and the listener chose to use them; the helper goes when they
// are off.
func TestUseAutomixFollowsSmart(t *testing.T) {
	a, made := automixTestApp(t, true)
	a.settings.setTransition(transitionSmart)
	a.useAutomix()
	if a.pl.Beats != nil || len(*made) != 0 || a.smartLevel() != "" {
		t.Fatal("installed but not chosen, and used")
	}
	a.settings.AutomixUse = true
	a.useAutomix()
	if a.pl.Beats == nil || len(*made) != 1 || a.smartLevel() != "完全体" {
		t.Fatalf("on: beats %v, %d made, %s", a.pl.Beats != nil, len(*made), a.smartLevel())
	}
	a.useAutomix() // again: the same helper
	if len(*made) != 1 {
		t.Fatalf("%d made", len(*made))
	}
	a.settings.setTransition(transitionFade)
	a.useAutomix()
	if a.pl.Beats != nil || !(*made)[0].closed {
		t.Fatal("off, and the helper kept")
	}

	b, made := automixTestApp(t, false)
	b.settings.setTransition(transitionSmart)
	b.settings.AutomixUse = true
	b.useAutomix()
	if b.pl.Beats != nil || len(*made) != 0 || b.smartLevel() != "" {
		t.Fatal("not installed, and run")
	}
}

// Deleting the models lets the helper go, and the runtime too, unless
// captions use it.
func TestDeleteAutomixKeepsCaptionsRuntime(t *testing.T) {
	for _, captions := range []bool{false, true} {
		a, made := automixTestApp(t, true)
		oldCap := modelInstalled
		modelInstalled = func(string) bool { return captions }
		removed := make(chan bool, 2)
		removeAutomix = func(string) error { removed <- false; return nil }
		removeRuntime = func(string) error { removed <- true; return nil }
		a.settings.setTransition(transitionSmart)
		a.settings.AutomixUse = true
		a.useAutomix()
		a.deleteAutomix()
		if a.pl.Beats != nil || !(*made)[0].closed || a.smartLevel() != "" {
			t.Fatal("deleted, and still used")
		}
		var runtime bool
		for i := 0; i < 2; i++ {
			select {
			case r := <-removed:
				runtime = runtime || r
			case <-time.After(200 * time.Millisecond):
			}
		}
		if runtime == captions {
			t.Errorf("captions %v: runtime removed %v", captions, runtime)
		}
		modelInstalled = oldCap
	}
}

// Under 歌曲过渡 set to 智能, the models' row offers their download.
func TestAutomixRowDownloads(t *testing.T) {
	a, _ := automixTestApp(t, false)
	a.settings.setTransition(transitionSmart)
	a.openSettingsAt(settingsPlayback)
	tt := ui.NewTester(a.view, 1200, 900)
	settle(tt)
	if _, ok := tt.Find("完全体模型"); !ok {
		t.Fatal("no row for the models")
	}
	// Its 下载 asks first: TestAutomixDownloadAsksFirst.

	// Not 智能: no row.
	a.settings.setTransition(transitionFade)
	settle(tt)
	if _, ok := tt.Find("完全体模型"); ok {
		t.Error("the models' row without smart transitions")
	}
}

type fakeStems struct{ paths []string }

func (f *fakeStems) Stems(_ context.Context, _ []float32, _ int, path string) (automix.Stems, error) {
	f.paths = append(f.paths, path)
	return automix.Stems{Path: path}, os.WriteFile(path, []byte("x"), 0o644)
}

// Each stretch's stems go to a file named for its key, and only the
// newest stemsKept stay.
func TestStemsForKeepsTheNewest(t *testing.T) {
	dir := t.TempDir()
	f := &fakeStems{}
	find := stemsFor(f, dir)
	at := time.Now().Add(-time.Hour)
	for i := range 6 {
		key := fmt.Sprintf("%d-end", i)
		if _, err := find(context.Background(), key, nil, 44100); err != nil {
			t.Fatal(err)
		}
		// Older ones older on disk, whatever the clock's grain.
		os.Chtimes(filepath.Join(dir, key+".stems"), at.Add(time.Duration(i)*time.Minute), at.Add(time.Duration(i)*time.Minute))
	}
	if f.paths[5] != filepath.Join(dir, "5-end.stems") {
		t.Errorf("path %s", f.paths[5])
	}
	es, _ := os.ReadDir(dir)
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	if len(names) != stemsKept || names[0] != "2-end.stems" {
		t.Errorf("kept %v", names)
	}
}

// 使用完全体 is offered under 智能混音 once the models are installed, off
// until turned on; 鼓点加花 only while they are in use.
func TestAutomixRowsFollowUse(t *testing.T) {
	for _, c := range []struct{ installed, use, useRow, buildRow bool }{
		{false, false, false, false},
		{false, true, false, false},
		{true, false, true, false},
		{true, true, true, true},
	} {
		a, _ := automixTestApp(t, c.installed)
		a.settings.setTransition(transitionSmart)
		a.settings.AutomixUse = c.use
		a.openSettingsAt(settingsPlayback)
		tt := ui.NewTester(a.view, 1200, 900)
		settle(tt)
		_, useRow := tt.Find("使用完全体")
		_, buildRow := tt.Find("鼓点加花")
		if useRow != c.useRow || buildRow != c.buildRow {
			t.Errorf("%+v: 使用完全体 %v, 鼓点加花 %v", c, useRow, buildRow)
		}
	}
	if defaultSettings().AutomixUse {
		t.Error("the models used by default")
	}
}

// 下载 asks first, saying what the models cost; only its own 下载 starts
// the download.
func TestAutomixDownloadAsksFirst(t *testing.T) {
	a, _ := automixTestApp(t, false)
	old := downloadAutomix
	t.Cleanup(func() { downloadAutomix = old })
	downloadAutomix = func(ctx context.Context, dir string, progress func(done, total int64)) error {
		<-ctx.Done()
		return ctx.Err()
	}
	a.settings.setTransition(transitionSmart)
	a.openSettingsAt(settingsPlayback)
	tt := ui.NewTester(a.view, 1200, 900)
	settle(tt)
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if !a.automix.asking || a.automix.model.downloading {
		t.Fatalf("asking %v, downloading %v", a.automix.asking, a.automix.model.downloading)
	}
	if _, ok := tt.Find("下载完全体模型？"); !ok {
		t.Fatal("no dialog")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if a.automix.asking || a.automix.model.downloading {
		t.Fatal("cancelled, and downloading")
	}
	// The settings away, the only 下载 is the dialog's.
	a.settingsView.open = false
	a.automix.asking = true
	settle(tt)
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if !a.automix.model.downloading {
		t.Fatal("not downloading after 下载")
	}
	a.cancelAutomixDownload()
}
