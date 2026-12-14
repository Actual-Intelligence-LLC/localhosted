//go:build unix && !linux

package tunnel

import "os/exec"

// setProcAttrs is a no-op here. These platforms have no parent-death signal,
// and keeping the tunnel in lqr's process group lets a terminal Ctrl+C reach it
// during startup. The cost is no group kill for wrapper descendants.
func setProcAttrs(*exec.Cmd) {}
