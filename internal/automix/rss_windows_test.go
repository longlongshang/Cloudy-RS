package automix

import (
	"syscall"
	"unsafe"
)

func rss() string {
	type pmc struct {
		cb, faults                          uint32
		peak, ws, qpp, qp, qnp, qn, pf, ppf uintptr
	}
	var c pmc
	c.cb = uint32(unsafe.Sizeof(c))
	p := syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	h, _ := syscall.GetCurrentProcess()
	p.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.cb))
	return fmtMB(c.ws) + " peak " + fmtMB(c.peak)
}

func fmtMB(n uintptr) string { return itoa(int(n>>20)) + " MB" }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}
