// Package notice collects user-facing warnings so the JSON summary can
// include everything that was printed to stderr.
package notice

import (
	"fmt"
	"os"
	"sync"
)

var (
	mu    sync.Mutex
	items []string
)

// Warnf prints a warning to stderr and records it for the JSON summary.
func Warnf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	mu.Lock()
	items = append(items, msg)
	mu.Unlock()
	fmt.Fprintf(os.Stderr, "lqr WARNING: %s\n", msg)
}

// Warnings returns a copy of the recorded warnings in occurrence order.
func Warnings() []string {
	mu.Lock()
	defer mu.Unlock()
	out := make([]string, len(items))
	copy(out, items)
	return out
}

// Reset clears the recorded warnings.
func Reset() {
	mu.Lock()
	items = nil
	mu.Unlock()
}
