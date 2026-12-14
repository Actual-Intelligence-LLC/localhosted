//go:build linux

package tunnel

import (
	"os/exec"
	"syscall"
)

// killProcess kills the tunnel's process group, so a wrapper script cannot
// leave the real cloudflared behind.
func killProcess(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		_ = cmd.Process.Kill()
	}
}
