//go:build !windows

package app

// keepOverTaskbar keeps a window over the taskbar: on Windows only.
func keepOverTaskbar(hwnd uintptr) bool { return false }
