//go:build !unix

package tunnel

import "os/exec"

// killProcess kills the direct child. On Windows the job object covers its
// descendants.
func killProcess(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
