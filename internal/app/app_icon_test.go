package app

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// A picture too small for an icon is turned away, a big enough one is cut
// into the icon's 512 square.
func TestCustomIconSize(t *testing.T) {
	write := func(w, h int) string {
		p := filepath.Join(t.TempDir(), "pic.png")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := customIconFrom(write(400, customIconMin-1)); !errors.Is(err, errIconSmall) {
		t.Fatalf("a picture %d high: %v, want errIconSmall", customIconMin-1, err)
	}
	data, err := customIconFrom(write(600, customIconMin))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 512 || b.Dy() != 512 {
		t.Fatalf("icon is %v", b)
	}
}

// Every look but the listener's own has its picture embedded, light and
// dark, in the window and on the taskbar; the cat is one picture for both.
func TestBrandIconsEmbedded(t *testing.T) {
	for _, l := range iconLooks {
		if l.id == "custom" {
			continue
		}
		for _, dark := range []bool{false, true} {
			for _, taskbar := range []bool{false, true} {
				f := brandFile(l.id, dark, taskbar)
				if _, err := brandIcons.ReadFile(f); err != nil {
					t.Errorf("%s dark=%v taskbar=%v: %v", l.label, dark, taskbar, err)
				}
			}
		}
	}
	if a, b := brandFile("cat", false, true), brandFile("cat", true, false); a != "brand/icon-cat.png" || b != a {
		t.Errorf("cat is %s / %s", a, b)
	}
}
