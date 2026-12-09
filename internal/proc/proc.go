package proc

import (
	"path/filepath"
	"strings"
)

// sameBase compares executable basenames, ignoring directory and .exe.
func sameBase(got, want string) bool {
	got = strings.TrimSuffix(strings.ToLower(filepath.Base(got)), ".exe")
	want = strings.TrimSuffix(strings.ToLower(want), ".exe")
	return got == want
}
