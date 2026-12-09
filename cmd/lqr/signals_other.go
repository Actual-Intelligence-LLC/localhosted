//go:build !windows && !unix

package main

import "os"

// Only Ctrl+C is portable on non-Windows, non-Unix targets.
func signals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
