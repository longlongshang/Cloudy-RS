package ocr

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

var (
	combase             = windows.NewLazySystemDLL("combase.dll")
	roInitialize        = combase.NewProc("RoInitialize")
	roUninitialize      = combase.NewProc("RoUninitialize")
	roActivationFactory = combase.NewProc("RoGetActivationFactory")
	windowsCreateString = combase.NewProc("WindowsCreateString")
	windowsDeleteString = combase.NewProc("WindowsDeleteString")
	windowsGetString    = sync.OnceValue(func() func(uintptr, *uint32) *uint16 {
		var get func(uintptr, *uint32) *uint16
		purego.RegisterFunc(&get, combase.NewProc("WindowsGetStringRawBuffer").Addr())
		return get
	})
)

// These objects and their vtable entries are owned by WinRT.
type winObject struct {
	vtable *[11]uintptr
}

const (
	rpcChangedMode = syscall.Errno(0x80010106)
	classMissing   = syscall.Errno(0x80040154)
)

func hresult(hr uintptr) error {
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	return nil
}

func startWinRT() (func(), error) {
	runtime.LockOSThread()
	if err := roInitialize.Find(); err != nil {
		runtime.UnlockOSThread()
		return nil, ErrUnsupported
	}
	const multithreaded = 1
	hr, _, _ := roInitialize.Call(multithreaded)
	switch err := hresult(hr); err {
	case nil:
		return func() {
			roUninitialize.Call()
			runtime.UnlockOSThread()
		}, nil
	case rpcChangedMode:
		// The caller's thread already belongs to a COM apartment.
		return runtime.UnlockOSThread, nil
	default:
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("ocr: RoInitialize: %w", err)
	}
}

func makeHString(s string) (uintptr, error) {
	raw, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h uintptr
	hr, _, _ := windowsCreateString.Call(uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw)-1), uintptr(unsafe.Pointer(&h)))
	return h, hresult(hr)
}

func factory(class string, iid *windows.GUID) (*winObject, error) {
	h, err := makeHString(class)
	if err != nil {
		return nil, err
	}
	defer windowsDeleteString.Call(h)
	var obj *winObject
	hr, _, _ := roActivationFactory.Call(h, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&obj)))
	return obj, hresult(hr)
}

func (obj *winObject) release() {
	syscall.SyscallN(obj.vtable[2], uintptr(unsafe.Pointer(obj)))
}

func (obj *winObject) query(iid *windows.GUID) (*winObject, error) {
	var out *winObject
	hr, _, _ := syscall.SyscallN(obj.vtable[0], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, hresult(hr)
}

func (obj *winObject) get(slot int, out unsafe.Pointer) error {
	hr, _, _ := syscall.SyscallN(obj.vtable[slot], uintptr(unsafe.Pointer(obj)), uintptr(out))
	return hresult(hr)
}

func (obj *winObject) object(slot int) (*winObject, error) {
	var out *winObject
	err := obj.get(slot, unsafe.Pointer(&out))
	return out, err
}

func (obj *winObject) objectArg(slot int, arg uintptr) (*winObject, error) {
	var out *winObject
	hr, _, _ := syscall.SyscallN(obj.vtable[slot], uintptr(unsafe.Pointer(obj)), arg, uintptr(unsafe.Pointer(&out)))
	return out, hresult(hr)
}

// IVectorView<T> uses GetAt and Size at slots 6 and 7 for all OCR object types.
func (obj *winObject) each(visit func(*winObject) error) error {
	var count uint32
	if err := obj.get(7, unsafe.Pointer(&count)); err != nil {
		return err
	}
	for i := uint32(0); i < count; i++ {
		item, err := obj.objectArg(6, uintptr(i))
		if err != nil {
			return err
		}
		err = visit(item)
		item.release()
		if err != nil {
			return err
		}
	}
	return nil
}

func (obj *winObject) text(slot int) (string, error) {
	var h uintptr
	if err := obj.get(slot, unsafe.Pointer(&h)); err != nil {
		return "", err
	}
	defer windowsDeleteString.Call(h)
	var size uint32
	raw := windowsGetString()(h, &size)
	return windows.UTF16ToString(unsafe.Slice(raw, size)), nil
}
