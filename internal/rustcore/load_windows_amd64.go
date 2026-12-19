package rustcore

import (
	"log"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func init() {
	path := linkedLibrary
	if path == "" {
		exe, err := os.Executable()
		if err != nil {
			return
		}
		path = filepath.Join(filepath.Dir(exe), "cloudy_core.dll")
	}
	if err := load(path); err != nil {
		if linkedLibrary != "" {
			panic(err)
		}
		log.Printf("Cloudy-RS: using Go backend (%v)", err)
	}
}

// Load only the packaged library, never one from the working directory or PATH.
// The versioned exports stay valid until process exit.
func load(path string) error {
	handle, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32|windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR)
	if err != nil {
		return err
	}
	var lyrics, fft, parseHeader, pcm uintptr
	var create, free, seek, process uintptr
	for name, addr := range map[string]*uintptr{
		"cloudy_lyrics_v1": &lyrics, "cloudy_fft_v1": &fft,
		"cloudy_header_v1": &parseHeader, "cloudy_pcm_v1": &pcm,
		"cloudy_fx_create_v1": &create, "cloudy_fx_free_v1": &free,
		"cloudy_fx_seek_v1": &seek, "cloudy_fx_process_v1": &process,
	} {
		*addr, err = windows.GetProcAddress(handle, name)
		if err != nil {
			windows.FreeLibrary(handle)
			return err
		}
	}

	createFX = func(rate int) uintptr {
		h, _, _ := syscall.SyscallN(create, uintptr(rate))
		return h
	}
	freeFX = func(h uintptr) { syscall.SyscallN(free, h) }
	resetFX = func(h uintptr) bool {
		ok, _, _ := syscall.SyscallN(seek, h)
		return ok == 1
	}
	processFX = func(h uintptr, c *Effects, glide bool, x []float32) bool {
		var smooth uintptr
		if glide {
			smooth = 1
		}
		ok, _, _ := syscall.SyscallN(process, h, uintptr(unsafe.Pointer(c)), smooth,
			uintptr(unsafe.Pointer(unsafe.SliceData(x))), uintptr(len(x)))
		return ok == 1
	}
	parse = func(format int, text string, marks []Mark) int {
		n, _, _ := syscall.SyscallN(lyrics, uintptr(format),
			uintptr(unsafe.Pointer(unsafe.StringData(text))), uintptr(len(text)),
			uintptr(unsafe.Pointer(&marks[0])), uintptr(len(marks)))
		return int(n)
	}
	transform = func(x []complex128) bool {
		ok, _, _ := syscall.SyscallN(fft, uintptr(unsafe.Pointer(&x[0])), uintptr(len(x)))
		return ok == 1
	}
	header = func(data []byte, total uint64, out *PCM) bool {
		ok, _, _ := syscall.SyscallN(parseHeader, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)),
			uintptr(total), uintptr(unsafe.Pointer(out)))
		return ok == 1
	}
	decode = func(f *PCM, src []byte, dst []float32) bool {
		ok, _, _ := syscall.SyscallN(pcm, uintptr(unsafe.Pointer(f)),
			uintptr(unsafe.Pointer(&src[0])), uintptr(len(src)), uintptr(unsafe.Pointer(&dst[0])), uintptr(len(dst)))
		return ok == 1
	}
	return nil
}
