//go:build !windows && !unix

package state

import "os"

// Advisory file locking is only implemented for Windows and Unix. On other
// targets the state API still works, without cross-process serialization.
func lockFile(*os.File) error { return nil }

func tryLockFile(*os.File) (bool, error) { return false, nil }

func unlockFile(*os.File) error { return nil }
