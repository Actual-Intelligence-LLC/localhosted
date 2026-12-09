//go:build unix

package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// Alive reports whether pid is a live process. Signal 0 probes without
// delivering anything; EPERM means it exists but belongs to someone else.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Matches reports whether pid's executable basename equals name, so a reused
// PID is never killed as if it were our tunnel.
func Matches(pid int, name string) bool {
	if !Alive(pid) {
		return false
	}
	if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil {
		return sameBase(exe, name)
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return false
	}
	return sameBase(strings.TrimSpace(string(out)), name)
}
