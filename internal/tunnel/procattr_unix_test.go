//go:build unix && !linux

package tunnel

import (
	"os/exec"
	"testing"
)

func TestSetProcAttrs(t *testing.T) {
	cmd := exec.Command("true")
	setProcAttrs(cmd)
	if cmd.SysProcAttr != nil {
		t.Fatalf("SysProcAttr = %+v, want nil on this platform", cmd.SysProcAttr)
	}
}
