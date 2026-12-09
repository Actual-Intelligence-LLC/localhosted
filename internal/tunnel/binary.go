package tunnel

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// tailscaleBinary resolves the tailscale CLI. PATH first, then the install
// locations used by the desktop app, then the bare name so exec still reports
// the familiar "not found" error when nothing is installed.
func tailscaleBinary() string {
	p, _ := lookupBinary("tailscale", tailscaleCandidates())
	return p
}

// cloudflaredBinary resolves the cloudflared CLI the same way.
func cloudflaredBinary() string {
	p, _ := lookupBinary("cloudflared", cloudflaredCandidates())
	return p
}

// lookupBinary returns the resolved path and whether it exists. When nothing
// is found it returns name unchanged.
func lookupBinary(name string, candidates []string) (string, bool) {
	if p, err := exec.LookPath(name); err == nil {
		return p, true
	}
	for _, p := range candidates {
		if binaryExists(p) {
			return p, true
		}
	}
	return name, false
}

func binaryExists(path string) bool {
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

func tailscaleCandidates() []string {
	switch runtime.GOOS {
	case "windows":
		var out []string
		for _, dir := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
			if dir != "" {
				out = append(out, filepath.Join(dir, "Tailscale", "tailscale.exe"))
			}
		}
		return out
	case "darwin":
		return []string{
			"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
			"/usr/local/bin/tailscale",
			"/opt/homebrew/bin/tailscale",
		}
	}
	// linux and friends: PATH is authoritative.
	return nil
}

func cloudflaredCandidates() []string {
	switch runtime.GOOS {
	case "windows":
		var out []string
		for _, dir := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
			if dir != "" {
				out = append(out, filepath.Join(dir, "cloudflared", "cloudflared.exe"))
			}
		}
		out = append(out,
			joinIfSet(os.Getenv("LOCALAPPDATA"), "Microsoft", "WinGet", "Links", "cloudflared.exe"),
			joinIfSet(os.Getenv("USERPROFILE"), "scoop", "shims", "cloudflared.exe"),
		)
		return out
	case "darwin":
		return []string{
			"/usr/local/bin/cloudflared",
			"/opt/homebrew/bin/cloudflared",
		}
	}
	return nil
}

// joinIfSet avoids a cwd-relative path when base is unset.
func joinIfSet(base string, elems ...string) string {
	if base == "" {
		return ""
	}
	return filepath.Join(append([]string{base}, elems...)...)
}
