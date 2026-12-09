package tunnel

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func exeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func TestLookupBinaryCandidate(t *testing.T) {
	dir := t.TempDir()
	cand := filepath.Join(dir, exeName("lqr-probe-binary"))
	if err := os.WriteFile(cand, []byte{}, 0o755); err != nil {
		t.Fatal(err)
	}

	got, ok := lookupBinary(exeName("lqr-probe-not-on-path"), []string{"", cand})
	if !ok || got != cand {
		t.Fatalf("got %q ok=%v, want %q ok=true", got, ok, cand)
	}
}

func TestLookupBinaryFallback(t *testing.T) {
	name := exeName("lqr-probe-missing")
	got, ok := lookupBinary(name, []string{"", filepath.Join(t.TempDir(), name)})
	if ok || got != name {
		t.Fatalf("got %q ok=%v, want %q ok=false", got, ok, name)
	}
}

func TestLookupBinaryPATHWins(t *testing.T) {
	name := exeName("lqr-probe-priority")
	binDir := t.TempDir()
	onPath := filepath.Join(binDir, name)
	if err := os.WriteFile(onPath, []byte{}, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(other, []byte{}, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	got, ok := lookupBinary(name, []string{other})
	if !ok || got != onPath {
		t.Fatalf("got %q ok=%v, want %q ok=true", got, ok, onPath)
	}
}

// TestTailscaleKnownPathWindows covers the desktop-app install location without
// touching the real %ProgramFiles%.
func TestTailscaleKnownPathWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only install layout")
	}
	root := t.TempDir()
	want := filepath.Join(root, "Tailscale", "tailscale.exe")
	if err := os.MkdirAll(filepath.Dir(want), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(want, []byte{}, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ProgramFiles", root)
	t.Setenv("ProgramFiles(x86)", "")

	if got := tailscaleBinary(); got != want {
		t.Fatalf("tailscaleBinary() = %q, want %q", got, want)
	}
}
