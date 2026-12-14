package onnx

import (
	"syscall"
	"unsafe"
)

func openLibrary(path string) (uintptr, error) {
	h, err := syscall.LoadLibrary(path)
	return uintptr(h), err
}

func librarySymbol(h uintptr, name string) (uintptr, error) {
	return syscall.GetProcAddress(syscall.Handle(h), name)
}

// modelPath is ORTCHAR_T*: wide characters on Windows. The caller keeps
// the returned pointer alive across the call.
func modelPath(path string) unsafe.Pointer {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	return unsafe.Pointer(p)
}
