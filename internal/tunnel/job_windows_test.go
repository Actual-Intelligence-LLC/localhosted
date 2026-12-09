//go:build windows

package tunnel

import (
	"io"
	"os/exec"
	"testing"
	"time"
)

// TestJobKillsChildOnClose checks the KILL_ON_JOB_CLOSE contract: closing the
// job handle alone must terminate the assigned child.
func TestJobKillsChildOnClose(t *testing.T) {
	cmd := exec.Command("ping.exe", "-n", "60", "127.0.0.1")
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	job, err := attachJob(cmd.Process.Pid)
	if err != nil {
		cmd.Process.Kill()
		t.Fatalf("attachJob: %v", err)
	}
	if err := job.Close(); err != nil {
		cmd.Process.Kill()
		t.Fatalf("close job: %v", err)
	}

	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		t.Fatal("child survived closing the job object")
	}
}
