package app

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// An .ico of the app's icon holds each size of iconSizes: bitmaps of
// their size, the largest a PNG of 256.
func TestEncodeICO(t *testing.T) {
	src, err := brandIcons.ReadFile(brandFile("", true, false))
	if err != nil {
		t.Fatal(err)
	}
	ico, err := encodeICO(src)
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	if le.Uint16(ico[2:]) != 1 || int(le.Uint16(ico[4:])) != len(iconSizes) {
		t.Fatalf("header %v", ico[:6])
	}
	for i, n := range iconSizes {
		d := ico[6+16*i:]
		size, at := le.Uint32(d[8:]), le.Uint32(d[12:])
		data := ico[at : at+size]
		if n == 256 {
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil || img.Bounds().Dx() != 256 {
				t.Fatalf("256: %v %v", err, img)
			}
			continue
		}
		if int(d[0]) != n || int(le.Uint32(data[4:])) != n || int(le.Uint32(data[8:])) != 2*n {
			t.Fatalf("%d: entry says %d, bitmap %d×%d", n, d[0], le.Uint32(data[4:]), le.Uint32(data[8:]))
		}
		// Opaque in the middle, where the C's tile is.
		mid := 40 + 4*((n/2)*n+n/2)
		if data[mid+3] != 255 {
			t.Fatalf("%d: middle alpha %d", n, data[mid+3])
		}
	}
}

// makeShortcut writes a shortcut at lnk to target.
func makeShortcut(t *testing.T, lnk, target, icon string) {
	t.Helper()
	err := withCOM(func() error {
		s, err := newShellLink()
		if err != nil {
			return err
		}
		defer s.release()
		p, _ := windows.UTF16PtrFromString(target)
		if err := s.link.call(linkSetPath, uintptr(unsafe.Pointer(p))); err != nil {
			return err
		}
		if icon != "" {
			if err := s.setIcon(icon); err != nil {
				return err
			}
		}
		f, _ := windows.UTF16PtrFromString(lnk)
		return s.file.call(persistSave, uintptr(unsafe.Pointer(f)), 1)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func shortcutIconOf(t *testing.T, lnk string) string {
	t.Helper()
	var at string
	err := withCOM(func() error {
		s, err := newShellLink()
		if err != nil {
			return err
		}
		defer s.release()
		if err := s.load(lnk); err != nil {
			return err
		}
		at, _ = s.icon()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// The shortcuts to the app take the icon chosen, and the icon the app was
// built with again once that is chosen back (#483); shortcuts to other
// apps, and an icon the listener gave a shortcut, stay as they are.
func TestShortcutsTakeTheIcon(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "app", "Cloudy.exe")
	other := filepath.Join(dir, "app", "Other.exe")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, nil, 0o644)
	os.WriteFile(other, nil, 0o644)
	ours := filepath.Join(dir, "icons")
	os.MkdirAll(ours, 0o755)
	ico := filepath.Join(ours, "cloudy-1.ico")
	links := filepath.Join(dir, "links")
	os.MkdirAll(links, 0o755)
	mine := filepath.Join(links, "Cloudy.lnk")
	theirs := filepath.Join(links, "Other.lnk")
	makeShortcut(t, mine, exe, "")
	makeShortcut(t, theirs, other, "")
	// The app may be told its own path in short 8.3 names, as the temporary
	// folder of a CI runner is (RUNNER~1), the shortcut keeping it long.
	exe = dosPath(exe)

	changed, err := pointShortcuts([]string{links}, exe, ico, ours)
	if err != nil || len(changed) != 1 || changed[0] != mine {
		t.Fatalf("changed %v, %v", changed, err)
	}
	if at := shortcutIconOf(t, mine); !samePath(at, ico) {
		t.Fatalf("Cloudy.lnk shows %q, want %q", at, ico)
	}
	if at := shortcutIconOf(t, theirs); at != "" {
		t.Fatalf("Other.lnk shows %q", at)
	}
	// Asked again, nothing changes: no notice to Explorer.
	if changed, _ := pointShortcuts([]string{links}, exe, ico, ours); len(changed) != 0 {
		t.Fatalf("changed again: %v", changed)
	}
	// Back to the icon the app was built with.
	if changed, err := pointShortcuts([]string{links}, exe, "", ours); err != nil || len(changed) != 1 {
		t.Fatalf("restore: %v, %v", changed, err)
	}
	if at := shortcutIconOf(t, mine); at != "" {
		t.Fatalf("Cloudy.lnk still shows %q", at)
	}
	// One the listener chose stays.
	own := filepath.Join(dir, "mine.ico")
	makeShortcut(t, mine, exe, own)
	if changed, _ := pointShortcuts([]string{links}, exe, "", ours); len(changed) != 0 {
		t.Fatalf("restore changed the listener's icon: %v", changed)
	}
	if at := shortcutIconOf(t, mine); !samePath(at, own) {
		t.Fatalf("Cloudy.lnk shows %q, want %q", at, own)
	}
}

// dosPath returns path in short 8.3 names, where the disk has them.
func dosPath(path string) string {
	p, _ := windows.UTF16PtrFromString(path)
	buf := make([]uint16, windows.MAX_PATH)
	n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return path
	}
	return windows.UTF16ToString(buf[:n])
}
