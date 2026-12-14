package proc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSameBase(t *testing.T) {
	cases := []struct {
		got, want string
		match     bool
	}{
		{"lqr", "lqr", true},
		{"lqr.exe", "lqr", true},
		{"LQR.EXE", "lqr.exe", true},
		{filepath.Join("C:", "tools", "lqr.exe"), "lqr", true},
		{"/usr/local/bin/lqr", "lqr", true},
		{filepath.Join("C:", "a", "cloudflared.exe"), "cloudflared", true},
		{filepath.Join("D:", "b", "cloudflared.exe"), "cloudflared.exe", true},
		{"tailscale", "cloudflared", false},
		{"lqr", "lqr2", false},
		{"", "lqr", false},
	}
	for _, tc := range cases {
		if got := sameBase(tc.got, tc.want); got != tc.match {
			t.Fatalf("sameBase(%q, %q) = %v, want %v", tc.got, tc.want, got, tc.match)
		}
	}
}

func TestAliveSelf(t *testing.T) {
	if !Alive(os.Getpid()) {
		t.Fatal("Alive(self) = false")
	}
	for _, pid := range []int{0, -1} {
		if Alive(pid) {
			t.Fatalf("Alive(%d) = true", pid)
		}
	}
}

func TestMatchesSelf(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !Matches(os.Getpid(), filepath.Base(exe)) {
		t.Fatalf("Matches(self, %q) = false", filepath.Base(exe))
	}
	if Matches(os.Getpid(), "definitely-not-this-binary") {
		t.Fatal("Matches(self, unrelated name) = true")
	}
}
