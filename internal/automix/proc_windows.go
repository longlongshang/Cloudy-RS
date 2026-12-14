package automix

import (
	"os/exec"
	"syscall"
)

// lowerPriority runs the helper below normal priority, so that decoding
// and the interface always come first.
func lowerPriority() {
	const belowNormal = 0x4000 // BELOW_NORMAL_PRIORITY_CLASS
	k := syscall.NewLazyDLL("kernel32.dll")
	self, _, _ := k.NewProc("GetCurrentProcess").Call()
	k.NewProc("SetPriorityClass").Call(self, belowNormal)
}

// hide starts the helper with no console window.
func hide(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}
