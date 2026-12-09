//go:build unix

package state

import (
	"os"
	"syscall"
)

// lockFile blocks until it holds an exclusive advisory lock on f. The kernel
// drops the lock when the process exits, so a crash cannot leave state wedged.
func lockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
}

func unlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
