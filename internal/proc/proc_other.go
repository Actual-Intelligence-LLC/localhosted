//go:build !windows && !unix

package proc

// Process inspection is unsupported on this target.
func Alive(int) bool { return false }

func Matches(int, string) bool { return false }
