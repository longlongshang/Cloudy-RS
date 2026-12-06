package app

import (
	"syscall"
	"unsafe"
)

var (
	procFindWindowExW = user32.NewProc("FindWindowExW")
	procGetWindowZ    = user32.NewProc("GetWindow")
)

// taskbarClasses are the classes of the taskbars: the main screen's, and
// those of the others.
var taskbarClasses = []string{"Shell_TrayWnd", "Shell_SecondaryTrayWnd"}

// taskbars returns the taskbars' windows.
func taskbars() []uintptr {
	var out []uintptr
	for _, class := range taskbarClasses {
		name, err := syscall.UTF16PtrFromString(class)
		if err != nil {
			continue
		}
		var after uintptr
		for range 16 {
			h, _, _ := procFindWindowExW.Call(0, after, uintptr(unsafe.Pointer(name)), 0)
			if h == 0 {
				break
			}
			out = append(out, h)
			after = h
		}
	}
	return out
}

// keepOverTaskbar puts hwnd, a window always on top, back over a taskbar
// it lies on that has come over it, and reports whether it had to. The
// taskbar is always on top too, and comes over the others so whenever it
// is pressed, or an app made it clear, as TranslucentTB does: lyrics left
// on it were under it, clicked or not (#360). hwnd goes just over it, not
// over all: what the taskbar opens, previews and lists, stays over hwnd.
func keepOverTaskbar(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	var r trayRect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return false
	}
	for _, bar := range taskbars() {
		if v, _, _ := procIsWindowVisible.Call(bar); v == 0 {
			continue
		}
		var b trayRect
		if ok, _, _ := procGetWindowRect.Call(bar, uintptr(unsafe.Pointer(&b))); ok == 0 || !rectsMeet(r, b) {
			continue
		}
		if !windowAbove(bar, hwnd) {
			continue
		}
		const gwHwndPrev = 3
		const hwndTopmost = ^uintptr(0)
		const swpNoSize, swpNoMove, swpNoActivate, swpNoOwnerZOrder = 0x0001, 0x0002, 0x0010, 0x0200
		after, _, _ := procGetWindowZ.Call(bar, gwHwndPrev)
		if after == 0 {
			after = hwndTopmost
		}
		procSetWindowPosMini.Call(hwnd, after, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoActivate|swpNoOwnerZOrder)
		return true
	}
	return false
}

// rectsMeet reports whether a and b overlap.
func rectsMeet(a, b trayRect) bool {
	return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom
}

// windowAbove reports whether the window a is above b: what is above b,
// always on top, is a few windows.
func windowAbove(a, b uintptr) bool {
	const gwHwndPrev = 3
	h := b
	for range 1024 {
		h, _, _ = procGetWindowZ.Call(h, gwHwndPrev)
		if h == 0 {
			return false
		}
		if h == a {
			return true
		}
	}
	return false
}
