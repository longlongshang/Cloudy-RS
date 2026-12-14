//go:build darwin || linux

package onnx

import (
	"unsafe"

	"github.com/ebitengine/purego"
)

func openLibrary(path string) (uintptr, error) {
	return purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
}

func librarySymbol(h uintptr, name string) (uintptr, error) { return purego.Dlsym(h, name) }

// modelPath is ORTCHAR_T*: plain char outside Windows.
func modelPath(path string) unsafe.Pointer { return unsafe.Pointer(cstr(path)) }
