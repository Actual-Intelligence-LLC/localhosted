//go:build windows

package main

import "os"

// Windows delivers console Ctrl+C as os.Interrupt. There is no SIGTERM or
// SIGHUP equivalent to subscribe to here.
func signals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
