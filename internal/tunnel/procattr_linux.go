//go:build linux

package tunnel

import (
	"os/exec"
	"syscall"
)

// setProcAttrs puts the tunnel in its own process group and asks the kernel to
// kill it if lqr dies without running stop (SIGKILL, crash). The group lets a
// wrapper script's children die with it on a normal stop.
func setProcAttrs(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
