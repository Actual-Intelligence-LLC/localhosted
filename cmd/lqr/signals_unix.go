//go:build unix

package main

import (
	"os"
	"syscall"
)

// signals covers Ctrl+C, `kill` (SIGTERM), and terminal close (SIGHUP) so
// teardown runs even when the supervisor's shell goes away.
func signals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}
