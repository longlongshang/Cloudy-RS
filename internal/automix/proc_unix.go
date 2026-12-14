//go:build darwin || linux

package automix

import (
	"os/exec"
	"syscall"
)

// lowerPriority runs the helper below normal priority, so that decoding
// and the interface always come first.
func lowerPriority() { syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10) }

func hide(*exec.Cmd) {}
