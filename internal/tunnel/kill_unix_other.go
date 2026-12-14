//go:build unix && !linux

package tunnel

import "os/exec"

// killProcess kills the direct child. The child stays in lqr's process group on
// these platforms, so a group kill could hit lqr itself.
func killProcess(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
