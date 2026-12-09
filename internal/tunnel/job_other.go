//go:build !windows

package tunnel

import "io"

// attachJob is a no-op elsewhere: closing a job handle is a Windows-only way
// to guarantee the child dies with the parent.
func attachJob(pid int) (io.Closer, error) { return nil, nil }
