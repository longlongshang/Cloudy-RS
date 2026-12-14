package app

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
)

func testReleaseUpdate(version string) *releaseUpdate {
	return &releaseUpdate{Version: version, portable: releaseAsset{URL: "https://example.invalid/update.zip"}}
}

// fakeUpdateCheck swaps the check for one that says it was asked, and an
// install that does nothing, until the returned function puts them back.
func fakeUpdateCheck(asked chan<- struct{}) func() {
	check, install := checkUpdate, installUpdate
	checkUpdate = func(context.Context, updateQuery) (*releaseUpdate, error) {
		select {
		case asked <- struct{}{}:
		default:
		}
		return nil, nil
	}
	installUpdate = func(*releaseUpdate, string, func(int64, int64)) error { return nil }
	return func() { checkUpdate, installUpdate = check, install }
}

// 自动安装更新 has the app install updates without asking, and turning off
// the reminder turns checking off with it, as nothing would find the updates
// to install.
func TestUpdateSettings(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.updates = true
	a.settingsView.tab = settingsAbout
	tt := ui.NewTester(a.settingsBody, 560, 3000)
	tt.Frame()
	// The row's title is labelled as its switch is: click the switch, at
	// the row's end.
	toggle := func(title, desc string) {
		t.Helper()
		_ = desc
		top, ok1 := tt.Find(title)
		if !ok1 {
			t.Fatalf("no row %s", title)
		}
		tt.ClickAt(560-30-14-22, top.Y+top.H/2)
		tt.Frame()
	}
	toggle("自动安装更新", "后台发现新版本时直接装好，下次打开软件时生效；手动检查仍会先问你")
	if !a.settings.UpdateInstall {
		t.Fatal("still asks before installing updates")
	}
	toggle("提醒新版本", "每天检查一次是否有新版本")
	if a.settings.UpdateChecks {
		t.Fatal("checks for updates still")
	}
	if tt.HasText("自动安装更新") {
		t.Error("offers installing updates with no checks to find them")
	}
}

// 检查更新 in the settings checks for updates as the user asked.
func TestCheckForUpdatesFromSettings(t *testing.T) {
	asked := make(chan struct{}, 1)
	defer fakeUpdateCheck(asked)()
	a := newTestApp()
	a.settings = defaultSettings()
	a.updates = true
	a.settingsView.tab = settingsAbout
	a.profile = &netease.Profile{UserID: 1}
	tt := ui.NewTester(a.settingsBody, 560, 3000)
	tt.Frame()
	if err := tt.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-asked:
	case <-time.After(2 * time.Second):
		t.Fatal("did not check for updates")
	}
}

// An update installed but not yet restarted into is not checked for, nor
// installed, again: this is still the version before, which would find it
// once more, and fail to install it over the files in use, "Access is
// denied". Asked, the pane opens on the restart.
func TestNoCheckOnceInstalled(t *testing.T) {
	asked := make(chan struct{}, 1)
	defer fakeUpdateCheck(asked)()
	a := newTestApp()
	a.settings = defaultSettings()
	a.update = updateState{ready: true, up: testReleaseUpdate("9.9.9")}
	for _, auto := range []bool{true, false} {
		a.update.open = false
		a.startCheck(auto)
		if a.update.checking || !a.update.ready {
			t.Fatalf("auto %v: checks again: %+v", auto, a.update)
		}
		if a.update.open == auto {
			t.Errorf("auto %v: the pane open is %v", auto, a.update.open)
		}
	}
	select {
	case <-asked:
		t.Fatal("checked for the update installed")
	case <-time.After(100 * time.Millisecond):
	}
}

// A check that finds nothing says so, one that finds an update offers it,
// and one that fails says why. With updates installed without asking, the
// app's own check installs one at once; a check the listener asked for
// offers it all the same, for them to choose whether to install it now.
func TestCheckedUpdates(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.checkedUpdates(nil, nil)
	if !a.update.checked || a.update.up != nil || a.update.err != "" {
		t.Fatalf("after an up-to-date check: %+v", a.update)
	}
	a.checkedUpdates(testReleaseUpdate("9.9.9"), nil)
	if a.update.up == nil || !a.update.open {
		t.Fatalf("an update found is not offered: %+v", a.update)
	}
	a.checkedUpdates(nil, errUpdatesDisabled)
	if a.update.err == "" || a.update.up != nil {
		t.Errorf("a failed check still offers an update or hides the error: %+v", a.update)
	}

	installed := make(chan struct{}, 1)
	real := installUpdate
	installUpdate = func(*releaseUpdate, string, func(int64, int64)) error {
		select {
		case installed <- struct{}{}:
		default:
		}
		return nil
	}
	defer func() { installUpdate = real }()
	a.settings.UpdateInstall = true
	a.update = updateState{auto: true}
	a.checkedUpdates(testReleaseUpdate("9.9.9"), nil)
	select {
	case <-installed:
	case <-time.After(2 * time.Second):
		t.Fatal("did not install the update it was told to")
	}
	if a.update.open {
		t.Error("the app's own check opened the pane to install")
	}
	a.update = updateState{open: true}
	a.checkedUpdates(testReleaseUpdate("9.9.10"), nil)
	select {
	case <-installed:
		t.Fatal("installed the update the listener checked for without asking")
	case <-time.After(100 * time.Millisecond):
	}
	if !a.update.open || a.update.downloading || a.update.up == nil {
		t.Errorf("the update the listener checked for is not offered: %+v", a.update)
	}
}

// The listener checking while the app's own check runs takes it over: with
// updates installed without asking, what it finds is still offered first
// (#129), as any check they asked for is.
func TestManualCheckTakesOverAutoCheck(t *testing.T) {
	release := make(chan struct{})
	installed := make(chan struct{}, 1)
	check, install := checkUpdate, installUpdate
	checkUpdate = func(context.Context, updateQuery) (*releaseUpdate, error) {
		<-release
		return testReleaseUpdate("9.9.9"), nil
	}
	installUpdate = func(*releaseUpdate, string, func(int64, int64)) error {
		select {
		case installed <- struct{}{}:
		default:
		}
		return nil
	}
	defer func() { checkUpdate, installUpdate = check, install }()

	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.UpdateInstall = true
	a.startCheck(true)
	if !a.update.checking || !a.update.auto {
		t.Fatalf("the app's own check did not start: %+v", a.update)
	}
	a.startCheck(false)
	if a.update.auto || !a.update.open {
		t.Fatalf("the listener's check did not take it over: %+v", a.update)
	}
	// What the check found lands (a.post runs nothing without a window).
	close(release)
	a.checkedUpdates(testReleaseUpdate("9.9.9"), nil)
	select {
	case <-installed:
		t.Fatal("installed the update without asking, the listener having checked")
	case <-time.After(100 * time.Millisecond):
	}
	if a.update.up == nil || !a.update.open || a.update.downloading {
		t.Errorf("the update is not offered: %+v", a.update)
	}
}

// A release with only an installer opens its download or release page and never tries to install in the background.
func TestInstallerOnlyUpdateLinks(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.UpdateInstall = true
	a.update.auto = true
	const installer = "https://github.com/longlongshang/cloudy/releases/download/v1.4.6.2-apple-lyrics/cloudy-setup-1.4.6.2-apple-lyrics-amd64.exe"
	a.checkedUpdates(&releaseUpdate{Version: "1.4.6.2", tag: "v1.4.6.2-apple-lyrics", installer: releaseAsset{URL: installer}}, nil)
	if a.update.downloading || !a.update.open {
		t.Fatal("installer-only release should be offered for manual download")
	}
	var opened string
	real := openUpdateLink
	openUpdateLink = func(url string) error { opened = url; return nil }
	t.Cleanup(func() { openUpdateLink = real })
	tt := ui.NewTester(a.view, 960, 640)
	tt.SetScale(0.5)
	tt.Frame()
	tt.Advance(time.Second)
	for _, tc := range []struct{ label, url string }{
		{"前往发布页", "https://github.com/longlongshang/cloudy/releases/tag/v1.4.6.2-apple-lyrics"},
		{"下载安装包", installer},
	} {
		if err := tt.Click(tc.label); err != nil {
			t.Fatal(err)
		}
		if opened != tc.url || a.update.downloading {
			t.Fatalf("clicking %s opened %q and downloading=%t", tc.label, opened, a.update.downloading)
		}
	}
	// A failed ZIP install still offers the matching installer.
	a.update.up.portable = releaseAsset{URL: "https://example.invalid/update.zip"}
	a.update.err = "模拟安装失败"
	opened = ""
	tt.Frame()
	if err := tt.Click("下载安装包"); err != nil || opened != installer {
		t.Fatalf("installer fallback after error = %q, %v", opened, err)
	}
}

// A locally installed version without release notes can still open the release list.
func TestMissingReleaseNotesOpensReleaseList(t *testing.T) {
	a := newTestApp()
	a.whatsNew = whatsNewState{open: true, version: "1.4.6.1"}
	var opened string
	real := openUpdateLink
	openUpdateLink = func(url string) error { opened = url; return nil }
	t.Cleanup(func() { openUpdateLink = real })
	tt := ui.NewTester(a.view, 1180, 820)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	if err := tt.Click("前往发布页"); err != nil {
		t.Fatal(err)
	}
	if opened != "https://github.com/longlongshang/cloudy/releases" {
		t.Errorf("opened %q", opened)
	}
}

// With NM_FRAMES set, saves the update pane in its states, in the light and
// the dark, for looking at them.
func TestUpdatePaneFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("set NM_FRAMES to a directory to save frames")
	}
	up := &releaseUpdate{
		Version:  "1.2.0",
		Date:     time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC),
		Notes:    "## 1.2.0\n\n- 设置里可以选背景色，深浅两套各自适配\n- 侧栏不再跟着封面变色\n- 修好了几个小问题",
		portable: releaseAsset{URL: "https://example.invalid/update.zip"},
	}
	save := func(name string, tt *ui.Tester) {
		tt.Advance(time.Second)
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	show := func(dark bool, u updateState) *ui.Tester {
		a := newTestApp()
		accentHome(a)
		a.update = u
		tt := ui.NewTester(a.view, 1280, 820)
		tt.SetDark(dark)
		return tt
	}
	for _, dark := range []bool{false, true} {
		appearance := "light"
		if dark {
			appearance = "dark"
		}
		save("update-found-"+appearance, show(dark, updateState{open: true, checked: true, up: up}))
	}
	save("update-checking", show(true, updateState{open: true, checking: true}))
	save("update-downloading", show(true, updateState{open: true, up: up, downloading: true, got: 38, total: 100}))
	save("update-ready", show(true, updateState{open: true, up: up, ready: true}))
	save("update-error", show(true, updateState{open: true, checked: true, err: updateError(errUpdatesDisabled)}))
	save("update-current", show(false, updateState{open: true, checked: true}))
}

// Cloud-nya's data moves to Cloudy's directory, rather than the data of the
// name before it, kept beside it too.
func TestMoveFromCloudNya(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Cloudy")
	for name, text := range map[string]string{lastName: "nya", oldName: "older"} {
		os.MkdirAll(filepath.Join(root, name), 0o700)
		os.WriteFile(filepath.Join(root, name, "settings.json"), []byte(text), 0o600)
	}
	os.MkdirAll(dir, 0o700)
	moveFromOldNames(dir)
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.json")); string(b) != "nya" {
		t.Fatalf("settings %q after moving", b)
	}
	if _, err := os.Stat(filepath.Join(root, oldName, "settings.json")); err != nil {
		t.Fatalf("the older data went too: %v", err)
	}
}

// The data kept under the app's old name moves to the directory of its
// name, which Path made empty, but not over data kept there already.
func TestMoveOldData(t *testing.T) {
	root := t.TempDir()
	old, dir := filepath.Join(root, oldName), filepath.Join(root, "MyGo 云音乐")
	os.MkdirAll(old, 0o700)
	os.WriteFile(filepath.Join(old, "settings.json"), []byte("old"), 0o600)
	os.MkdirAll(dir, 0o700)
	moveDir(old, dir)
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.json")); string(b) != "old" {
		t.Fatalf("settings %q after moving", b)
	}

	os.MkdirAll(old, 0o700)
	os.WriteFile(filepath.Join(old, "settings.json"), []byte("older"), 0o600)
	moveDir(old, dir)
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.json")); string(b) != "old" {
		t.Fatalf("settings %q, moved over what was there", b)
	}
}

// Download source preferences keep mirror-only downloads and fall back to GitHub for obsolete sources.
func TestUpdateSourceChoices(t *testing.T) {
	for source, want := range map[string][]string{
		"github": {""}, updateMirrors[0]: {updateMirrors[0]},
		"https://gone.example/": append([]string{""}, updateMirrors...),
	} {
		if got := updatePackageSources(source); !slices.Equal(got, want) {
			t.Errorf("download source %q: %q, want %q", source, got, want)
		}
	}
}
