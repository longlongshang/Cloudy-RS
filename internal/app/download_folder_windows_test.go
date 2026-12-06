package app

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// If Windows won't replace settings.json, keep both the displayed and
// active folder, and let the listener try again after the file is unlocked.
func TestDownloadFolderRetriesAfterSettingsUnlock(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "settings.json")
	a := testDownloadApp(t)
	a.dl.artDir = t.TempDir()
	a.settings.path = path
	if err := a.settings.save(); err != nil {
		t.Fatal(err)
	}
	before, gen := a.downloadFolder(), a.dl.scanGen
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	after := filepath.Join(t.TempDir(), "new music")
	func() {
		defer windows.CloseHandle(lock)
		a.setDownloadFolder(after)
		if a.downloadFolder() != before || a.dl.pathDraft != before || a.dl.scanGen != gen || a.toast == "" {
			t.Fatalf("failed save: active %q, displayed %q, scan %d, message %q", a.downloadFolder(), a.dl.pathDraft, a.dl.scanGen, a.toast)
		}
		if s := loadSettingsFrom(path); s.DownloadFolder != before {
			t.Fatalf("old setting lost: %q", s.DownloadFolder)
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
			t.Fatalf("left temporary files: %v, %v", entries, err)
		}
	}()
	a.setDownloadFolder(after)
	if a.downloadFolder() != after || loadSettingsFrom(path).DownloadFolder != after {
		t.Fatal("retry did not persist the new folder")
	}
}
