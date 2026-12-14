//go:build !unix

package tunnel

import "os/exec"

// setProcAttrs is a no-op here: Windows uses a job object instead.
func setProcAttrs(*exec.Cmd) {}
