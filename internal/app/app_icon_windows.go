package app

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/sys/windows"

	"github.com/egoist/mygo"
)

// On Windows the taskbar does not show the icon a window gives itself
// when a shortcut to the app is in the Start menu (#483): it shows the
// shortcut's. So the icon the settings choose also goes on the shortcuts
// to Cloudy in the Start menu, pinned to the taskbar and on the desktop,
// as an .ico of its own; the icon the app was built with is theirs again
// once chosen back. It is done again as the app starts, for an install
// or an update writes the shortcuts anew.

// canSetShortcutIcon tells whether the shortcuts take the icon chosen.
const canSetShortcutIcon = true

// iconSizes are the sizes in an .ico: the taskbar's and the Start menu's
// at 100% to 250%, and the large icons of Explorer.
var iconSizes = []int{16, 20, 24, 32, 40, 48, 64, 256}

// encodeICO makes an .ico of a square PNG: each size scaled from it, as a
// 32-bit bitmap, and the largest as a PNG, as Windows' own icons are.
func encodeICO(src []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	var entries [][]byte
	for _, n := range iconSizes {
		dst := image.NewNRGBA(image.Rect(0, 0, n, n))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
		if n >= 256 {
			var buf bytes.Buffer
			if err := png.Encode(&buf, dst); err != nil {
				return nil, err
			}
			entries = append(entries, buf.Bytes())
			continue
		}
		entries = append(entries, iconBitmap(dst))
	}
	var out bytes.Buffer
	le := binary.LittleEndian
	head := make([]byte, 6+16*len(entries))
	le.PutUint16(head[2:], 1) // an icon
	le.PutUint16(head[4:], uint16(len(entries)))
	at := len(head)
	for i, e := range entries {
		d := head[6+16*i:]
		n := iconSizes[i]
		if n < 256 {
			d[0], d[1] = byte(n), byte(n) // 0 is 256
		}
		le.PutUint16(d[4:], 1)  // planes
		le.PutUint16(d[6:], 32) // bits a pixel
		le.PutUint32(d[8:], uint32(len(e)))
		le.PutUint32(d[12:], uint32(at))
		at += len(e)
	}
	out.Write(head)
	for _, e := range entries {
		out.Write(e)
	}
	return out.Bytes(), nil
}

// iconBitmap is m as an icon's bitmap: a BITMAPINFOHEADER, the pixels in
// BGRA from the bottom row up, and an AND mask that hides nothing, the
// alpha doing that.
func iconBitmap(m *image.NRGBA) []byte {
	n := m.Bounds().Dx()
	maskRow := (n + 31) / 32 * 4
	b := make([]byte, 40+n*n*4+maskRow*n)
	le := binary.LittleEndian
	le.PutUint32(b[0:], 40)
	le.PutUint32(b[4:], uint32(n))
	le.PutUint32(b[8:], uint32(2*n)) // the pixels and the mask
	le.PutUint16(b[12:], 1)
	le.PutUint16(b[14:], 32)
	le.PutUint32(b[20:], uint32(n*n*4))
	px := b[40:]
	for y := range n {
		row := m.Pix[(n-1-y)*m.Stride:]
		for x := range n {
			s, d := row[4*x:], px[4*(y*n+x):]
			d[0], d[1], d[2], d[3] = s[2], s[1], s[0], s[3]
		}
	}
	return b
}

// shortcutIconDir is where the .ico files the shortcuts show are kept.
func shortcutIconDir() string {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "shortcut-icons")
}

// setShortcutIcon has the shortcuts to Cloudy show icon, a PNG, or the
// icon Cloudy was built with for nil.
func setShortcutIcon(icon []byte) error {
	if isolatedProfile {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := shortcutIconDir()
	if dir == "" {
		return nil
	}
	ico := ""
	if icon != nil {
		// A name of its own for each picture: Windows keeps the icons of
		// a file by its name, and would show the last one under the old.
		ico = filepath.Join(dir, fmt.Sprintf("cloudy-%08x.ico", crc32.ChecksumIEEE(icon)))
		if _, err := os.Stat(ico); err != nil {
			data, err := encodeICO(icon)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(ico, data, 0o644); err != nil {
				return err
			}
		}
	}
	changed, err := pointShortcuts(shortcutDirs(), exe, ico, dir)
	if len(changed) > 0 {
		notify := windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify")
		for _, lnk := range changed {
			if p, perr := windows.UTF16PtrFromString(lnk); perr == nil {
				notify.Call(0x00002000, 0x0005, uintptr(unsafe.Pointer(p)), 0) // SHCNE_UPDATEITEM, SHCNF_PATHW
			}
		}
		// The taskbar reads the shortcut's icon again only on this.
		notify.Call(0x08000000, 0, 0, 0) // SHCNE_ASSOCCHANGED
	}
	if err == nil {
		// The icons no shortcut shows any more.
		old, _ := filepath.Glob(filepath.Join(dir, "cloudy-*.ico"))
		for _, f := range old {
			if !strings.EqualFold(f, ico) {
				os.Remove(f)
			}
		}
	}
	return err
}

// shortcutDirs are the folders shortcuts to Cloudy are in: the Start
// menu's, which the installer writes, the taskbar's pinned ones and the
// desktop.
func shortcutDirs() []string {
	var dirs []string
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Programs, windows.FOLDERID_Desktop} {
		if d, err := windows.KnownFolderPath(id, 0); err == nil {
			dirs = append(dirs, d)
		}
	}
	if d, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, 0); err == nil {
		dirs = append(dirs, filepath.Join(d, `Microsoft\Internet Explorer\Quick Launch\User Pinned\TaskBar`))
	}
	return dirs
}

var (
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	coInitializeEx   = ole32.NewProc("CoInitializeEx")
	coUninitialize   = ole32.NewProc("CoUninitialize")
	coCreateInstance = ole32.NewProc("CoCreateInstance")

	clsidShellLink = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW  = windows.GUID{Data1: 0x000214f9, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// comObject is a COM object, by its table of methods; the indices of
// IShellLinkW's and IPersistFile's follow, IUnknown's three first.
type comObject struct{ vtable *[21]uintptr }

const (
	comQueryInterface = 0
	comRelease        = 2
	linkGetPath       = 3
	linkGetIconLoc    = 16
	linkSetIconLoc    = 17
	linkSetPath       = 20
	persistLoad       = 5
	persistSave       = 6
)

func (o *comObject) call(method int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(o.vtable[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(hr) < 0 {
		return fmt.Errorf("COM method %d: HRESULT %#08x", method, uint32(hr))
	}
	return nil
}

func (o *comObject) release() { o.call(comRelease) }

// shellLink is a shortcut, as IShellLinkW and IPersistFile.
type shellLink struct{ link, file *comObject }

func newShellLink() (*shellLink, error) {
	var link *comObject
	hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&link)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("CoCreateInstance(ShellLink): HRESULT %#08x", uint32(hr))
	}
	var file *comObject
	if err := link.call(comQueryInterface, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&file))); err != nil {
		link.release()
		return nil, err
	}
	return &shellLink{link, file}, nil
}

func (s *shellLink) release() {
	s.file.release()
	s.link.release()
}

func (s *shellLink) load(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return s.file.call(persistLoad, uintptr(unsafe.Pointer(p)), 2) // STGM_READWRITE
}

func (s *shellLink) save() error { return s.file.call(persistSave, 0, 1) }

func (s *shellLink) target() string {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	if s.link.call(linkGetPath, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0) != nil {
		return ""
	}
	return windows.UTF16ToString(buf)
}

func (s *shellLink) icon() (string, int32) {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	var i int32
	if s.link.call(linkGetIconLoc, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&i))) != nil {
		return "", 0
	}
	return windows.UTF16ToString(buf), i
}

func (s *shellLink) setIcon(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return s.link.call(linkSetIconLoc, uintptr(unsafe.Pointer(p)), 0)
}

// withCOM runs fn on a thread of its own with COM started on it.
func withCOM(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := coInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	switch {
	case uint32(hr) == 0x80010106:
		// RPC_E_CHANGED_MODE: COM runs on the thread already, in the
		// other mode, which shortcuts work in as well.
	case int32(hr) < 0:
		return fmt.Errorf("CoInitializeEx: HRESULT %#08x", uint32(hr))
	default:
		defer coUninitialize.Call()
	}
	return fn()
}

// pointShortcuts has the shortcuts to exe in dirs show the icon of the
// file ico, or, for none, their target's again, if what they show is in
// ours, the folder of the icons Cloudy made: one the listener gave a
// shortcut stays. It returns the shortcuts it changed.
func pointShortcuts(dirs []string, exe, ico, ours string) (changed []string, err error) {
	err = withCOM(func() error {
		var errs []error
		for _, dir := range dirs {
			links, _ := filepath.Glob(filepath.Join(dir, "*.lnk"))
			for _, lnk := range links {
				done, err := pointShortcut(lnk, exe, ico, ours)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", lnk, err))
				}
				if done {
					changed = append(changed, lnk)
				}
			}
		}
		if len(errs) > 0 {
			return errs[0]
		}
		return nil
	})
	return changed, err
}

func pointShortcut(lnk, exe, ico, ours string) (bool, error) {
	s, err := newShellLink()
	if err != nil {
		return false, err
	}
	defer s.release()
	if err := s.load(lnk); err != nil {
		return false, err
	}
	if !samePath(s.target(), exe) {
		return false, nil
	}
	at, _ := s.icon()
	if samePath(at, ico) {
		return false, nil
	}
	if ico == "" && !strings.HasPrefix(strings.ToLower(filepath.Clean(at)), strings.ToLower(filepath.Clean(ours))+`\`) {
		return false, nil
	}
	if err := s.setIcon(ico); err != nil {
		return false, err
	}
	if err := s.save(); err != nil {
		return false, err
	}
	return true, nil
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	return strings.EqualFold(longPath(a), longPath(b))
}

// longPath returns path cleaned, its short 8.3 names, as RUNNER~1, made
// long: a shortcut keeps its target long, whichever way it was given.
func longPath(path string) string {
	path = filepath.Clean(path)
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
		switch {
		case err != nil || n == 0:
			return path // gone, or not a path of the disk
		case int(n) > len(buf):
			buf = make([]uint16, n)
		default:
			return windows.UTF16ToString(buf[:n])
		}
	}
}
