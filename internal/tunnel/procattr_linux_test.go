//go:build linux

package tunnel

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestSetProcAttrs(t *testing.T) {
	cmd := exec.Command("true")
	setProcAttrs(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid || cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL {
		t.Fatalf("SysProcAttr = %+v, want Setpgid and Pdeathsig SIGKILL", cmd.SysProcAttr)
	}
}
