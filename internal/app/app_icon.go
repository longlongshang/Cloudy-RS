package app

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/cloudmark"
)

// The app's icon as it runs (2026-12-09): the gradient C of the release,
// the same C in flat colours, the Siamese cat that was the icon before the
// C (2026-12-13), or a picture of the listener's own; the C in a light and
// a dark colouring that follow the app's theme. It goes on the
// taskbar (the window's icon) and the Dock while the app runs, in the
// about card and in the start; on Windows also on the shortcuts to the
// app, whose icon the taskbar shows over the window's (app_icon_windows.go).
// Finder keeps the icon the app was built with (icon/main.go). A build that
// is not the release ("Cloudy Test") has a warm icon on the taskbar and the Dock
// instead of the gradient, to tell it from the release beside it; in the
// window it shows the icons as the release does, to be tried.

//go:embed brand/icon-*.png
var brandIcons embed.FS

// iconLooks are the icons the settings offer, in order.
var iconLooks = []struct{ id, label string }{
	{"", "渐变"},
	{"solid", "纯色"},
	{"cat", "暹罗猫"},
	{"custom", "自定义"},
}

// testBuild tells whether this build is not the release, by its name.
var testBuild = sync.OnceValue(func() bool { return mygo.App.Name() != "Cloudy-RS" })

// brandFile is the embedded icon of a look, light or dark; on the
// taskbar, a test build's gradient is the warm one. The cat is one
// picture in either theme.
func brandFile(look string, dark, taskbar bool) string {
	name := "gradient"
	switch {
	case look == "solid" || look == "cat":
		name = look
	case taskbar && testBuild():
		name = "test"
	}
	if dark && look != "cat" {
		name += "-dark"
	}
	return "brand/icon-" + name + ".png"
}

var brandBitmaps sync.Map // file → *ui.Bitmap

// brandBitmap is the embedded icon of a look as a bitmap.
func brandBitmap(look string, dark bool) *ui.Bitmap {
	f := brandFile(look, dark, false)
	if b, ok := brandBitmaps.Load(f); ok {
		return b.(*ui.Bitmap)
	}
	data, err := brandIcons.ReadFile(f)
	if err != nil {
		log.Printf("brand: %v", err)
		return nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		log.Printf("brand: %v", err)
		return nil
	}
	b := ui.NewBitmap(img)
	brandBitmaps.Store(f, b)
	return b
}

// customIconPath is where the listener's own icon is kept, cut to the
// icon's square.
func customIconPath() string {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "app-icon.png")
}

var customIcon struct {
	sync.Mutex
	at  time.Time
	png []byte
	bmp *ui.Bitmap
}

// readCustomIcon is the listener's own icon, as a PNG and a bitmap, read
// again once it was chosen anew (at); nothing while there is none.
func readCustomIcon(at time.Time) ([]byte, *ui.Bitmap) {
	customIcon.Lock()
	defer customIcon.Unlock()
	if customIcon.png != nil && customIcon.at.Equal(at) {
		return customIcon.png, customIcon.bmp
	}
	data, err := os.ReadFile(customIconPath())
	if err != nil {
		return nil, nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, nil
	}
	customIcon.at, customIcon.png, customIcon.bmp = at, data, ui.NewBitmap(img)
	return customIcon.png, customIcon.bmp
}

// iconBitmap is the icon as the settings choose, for the about card, the
// start and the settings' own previews.
func (a *app) iconBitmap(look string, dark bool) *ui.Bitmap {
	if look == "custom" {
		if _, b := readCustomIcon(a.customIconAt); b != nil {
			return b
		}
		look = ""
	}
	return brandBitmap(look, dark)
}

// syncAppIcon gives the taskbar and the Dock the icon the settings choose,
// in the theme's colouring, when that changed. The release's own icon, the
// light gradient, is not given: the one the app was built with shows, as
// macOS draws it.
func (a *app) syncAppIcon(dark bool) {
	// A view built in a test has no window, nor the app's loop to set it on.
	if a.win == nil {
		return
	}
	look := a.settings.IconLook
	custom := []byte(nil)
	if look == "custom" {
		if custom, _ = readCustomIcon(a.customIconAt); custom == nil {
			look = ""
		}
	}
	key := look + "/" + map[bool]string{false: "light", true: "dark"}[dark] + "/" + a.customIconAt.String()
	if key == a.appIconKey {
		return
	}
	first := a.appIconKey == ""
	a.appIconKey = key
	built := look == "" && !dark && !testBuild() // the icon the app was built with
	data := custom
	if data == nil {
		var err error
		if data, err = brandIcons.ReadFile(brandFile(look, dark, true)); err != nil {
			return
		}
	}
	if canSetShortcutIcon {
		// From the start too: an install or an update writes the shortcuts
		// anew, with the icon the app was built with.
		shortcut := data
		if built {
			shortcut = nil
		}
		syncShortcutIcon(shortcut)
	}
	if first && built {
		return
	}
	if err := mygo.App.Dock.SetIcon(data); err != nil {
		log.Println("app icon:", err)
	}
}

// shortcutIcon is the icon the shortcuts are to show, which a goroutine
// gives them, one change at a time, the last asked for winning.
var shortcutIcon struct {
	sync.Mutex
	want    []byte
	pending bool
	running bool
}

// syncShortcutIcon has the shortcuts to the app show icon, a PNG, or the
// icon the app was built with for nil, off the main thread.
func syncShortcutIcon(icon []byte) {
	s := &shortcutIcon
	s.Lock()
	s.want, s.pending = icon, true
	if s.running {
		s.Unlock()
		return
	}
	s.running = true
	s.Unlock()
	go func() {
		for {
			s.Lock()
			if !s.pending {
				s.running = false
				s.Unlock()
				return
			}
			icon := s.want
			s.pending = false
			s.Unlock()
			if err := setShortcutIcon(icon); err != nil {
				log.Println("shortcut icon:", err)
			}
		}
	}()
}

// customIconMin is the least side of a picture for an icon: smaller, it
// blurs on the taskbar of a screen at 200%; customIconTip says what makes a
// good one, as the settings show it.
const customIconMin = 256

var customIconTip = fmt.Sprintf("PNG、JPG 或 WebP\n"+
	"至少 %d×%d 像素，512×512 以上最清晰\n"+
	"不是正方形的从中间裁成正方形\n"+
	"四角自动切成圆角，透明处保持透明", customIconMin, customIconMin)

var errIconSmall = errors.New("picture too small for an icon")

// pickCustomIcon asks for a picture and makes it the icon: cut to the
// middle square of it, in the icon's rounded square.
func (a *app) pickCustomIcon() {
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "选择图标图片",
			Filters: []mygo.FileFilter{{Name: "图片", Extensions: []string{"png", "jpg", "jpeg", "webp"}}}})
		if err != nil || len(paths) == 0 {
			return
		}
		data, err := customIconFrom(paths[0])
		if err == nil {
			err = os.WriteFile(customIconPath(), data, 0o644)
		}
		a.post(func() {
			if err != nil {
				log.Println("custom icon:", err)
				a.toast = "这张图片用不了，换一张试试"
				if errors.Is(err, errIconSmall) {
					a.toast = fmt.Sprintf("图片太小了，至少要 %d×%d 像素", customIconMin, customIconMin)
				}
				a.redraw()
				return
			}
			a.customIconAt = time.Now()
			a.settings.IconLook = "custom"
			a.changed()
		})
	}()
}

// customIconFrom cuts a picture into an icon: its middle square, filling
// the rounded square the app's own icon has, on the same grid.
func customIconFrom(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	if side < customIconMin {
		return nil, errIconSmall
	}
	sq := image.Rect(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2, 0, 0)
	sq.Max = sq.Min.Add(image.Pt(side, side))
	const size, content = 512, 472
	at := cloudmark.OnGrid(size, content)
	tile := cloudmark.Cover(cloudmark.Tile(), size, at)
	// The picture over the tile's square, then cut along its edge.
	x0 := int(at.OffX + cloudmark.TileX*at.Scale)
	art := image.NewNRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(art, image.Rect(x0, x0, x0+content, x0+content), src, sq, xdraw.Src, nil)
	out := image.NewNRGBA(art.Bounds())
	for i, cover := range tile.Pix {
		c := color.NRGBA{art.Pix[i*4], art.Pix[i*4+1], art.Pix[i*4+2], art.Pix[i*4+3]}
		out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2] = c.R, c.G, c.B
		out.Pix[i*4+3] = uint8(int(c.A) * int(cover) / 255)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// The C alone for the notification area, in the taskbar's other colour,
// and black for the menu bar of macOS, which tints it.
var (
	//go:embed tray/tray-light.png
	trayOnLight []byte
	//go:embed tray/tray-dark.png
	trayOnDark []byte
)

// trayIcon is the tray's icon for a taskbar dark or not, and whether it
// is a template (macOS).
func trayIcon(dark bool) ([]byte, bool) {
	switch {
	case runtime.GOOS == "darwin":
		return trayTemplate, true
	case dark:
		return trayOnDark, false
	}
	return trayOnLight, false
}
