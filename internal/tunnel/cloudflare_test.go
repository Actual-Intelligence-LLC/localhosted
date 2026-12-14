package tunnel

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestFindQuickURL(t *testing.T) {
	lines := map[string]string{
		"|  https://random-words-here.trycloudflare.com  |":                                                           "https://random-words-here.trycloudflare.com",
		"2026-12-06T10:00:00Z INF + https://abc-123.trycloudflare.com":                                                "https://abc-123.trycloudflare.com",
		`ERR failed to request quick Tunnel: Post "https://api.trycloudflare.com/tunnel": unexpected HTTP status 429`: "",
		"ERR api https://api.trycloudflare.com then https://real-abc.trycloudflare.com":                               "https://real-abc.trycloudflare.com",
		"2026-12-06T10:00:00Z INF Starting tunnel":                                                                    "",
		"":                     "",
		"https://example.com/": "",
	}
	for line, want := range lines {
		if got := findQuickURL(line); got != want {
			t.Fatalf("line %q: got %q want %q", line, got, want)
		}
	}
}

func TestStartError(t *testing.T) {
	banner := "INF Thank you for trying Cloudflare Tunnel. Doing so, without a Cloudflare account, is a quick way to experiment and try it out."
	cases := []struct {
		name      string
		tail      []string
		wants     []string
		wantsNot  []string
		throttled bool
		clean     bool
	}{
		{
			name:      "throttled",
			tail:      []string{banner, "INF Requesting new quick Tunnel on trycloudflare.com...", "ERR quick tunnel provisioning failed with status 429: [10000] Tunnelstore request failed"},
			wants:     []string{"rate-limiting", "retry later", "--via tailscale", "--lan"},
			wantsNot:  []string{"Thank you for trying"},
			throttled: true,
		},
		{
			name:      "throttled via the API status",
			tail:      []string{`ERR failed to request quick Tunnel: Post "https://api.trycloudflare.com/tunnel": unexpected HTTP status 429`},
			wants:     []string{"rate-limiting"},
			wantsNot:  []string{"api.trycloudflare.com"},
			throttled: true,
		},
		{
			name:     "port 4290 is not a throttle",
			tail:     []string{"ERR failed to connect to http://127.0.0.1:4290/health: dial tcp 127.0.0.1:4290: connectex: connection refused"},
			wants:    []string{"exited before publishing URL", "4290"},
			wantsNot: []string{"rate-limiting"},
		},
		{
			name:     "benign Tunnelstore line is not a throttle",
			tail:     []string{"ERR Tunnelstore request failed while reconciling cache (no status code)"},
			wants:    []string{"exited before publishing URL"},
			wantsNot: []string{"rate-limiting"},
		},
		{
			name:     "failed with status 4290 is not a throttle",
			tail:     []string{"ERR failed with status 4290"},
			wants:    []string{"exited before publishing URL"},
			wantsNot: []string{"rate-limiting"},
		},
		{
			name:     "unexpected HTTP status 4290 is not a throttle",
			tail:     []string{"ERR unexpected HTTP status 4290"},
			wants:    []string{"exited before publishing URL"},
			wantsNot: []string{"rate-limiting"},
		},
		{
			name:     "status 4290 is not a throttle",
			tail:     []string{"ERR unexpected status 4290 from the edge"},
			wants:    []string{"exited before publishing URL"},
			wantsNot: []string{"rate-limiting"},
		},
		{
			name:     "generic exit",
			tail:     []string{banner, "ERR failed to connect to the edge"},
			wants:    []string{"failed to connect to the edge", "exit status 1", "--via tailscale"},
			wantsNot: []string{"Thank you for trying", "rate-limiting"},
		},
		{
			name:     "no output",
			wants:    []string{"exited before publishing URL", "exit status 1"},
			wantsNot: []string{"rate-limiting"},
		},
		{
			name:     "control characters are stripped",
			tail:     []string{"\x1b[2J\x1b[31mEVIL\x07 \u009b31mC1 \u202eevil done"},
			wants:    []string{"EVIL", "C1", "evil"},
			wantsNot: []string{"\x1b", "\x07", "\u009b", "\u202e"},
			clean:    true,
		},
	}
	for _, tc := range cases {
		err := startError(fmt.Errorf("exit status 1"), tc.tail)
		for _, want := range tc.wants {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: %q missing %q", tc.name, err, want)
			}
		}
		for _, not := range tc.wantsNot {
			if strings.Contains(err.Error(), not) {
				t.Fatalf("%s: %q unexpectedly contains %q", tc.name, err, not)
			}
		}
		if got := errors.Is(err, ErrQuickTunnelThrottled); got != tc.throttled {
			t.Fatalf("%s: errors.Is(throttled) = %v, want %v", tc.name, got, tc.throttled)
		}
		if tc.clean {
			for _, r := range err.Error() {
				if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
					(r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
					t.Fatalf("%s: control rune %U in %q", tc.name, r, err)
				}
			}
		}
	}
}

func TestWithoutPasswordEnvStripsAnyCase(t *testing.T) {
	// Windows resolves LQR_PASSWORD case-insensitively, so the child filter
	// must match the key the same way or a lower-case variable leaks to
	// cloudflared/tailscale.
	t.Setenv("lqr_password", "secret-value")
	t.Setenv("LQR_KEEP_ME", "1")
	cmd := withoutPasswordEnv(exec.Command("echo"))
	sawKeep := false
	for _, kv := range cmd.Env {
		k, _, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, "LQR_PASSWORD") {
			t.Fatalf("password env survived the filter: %q", kv)
		}
		if kv == "LQR_KEEP_ME=1" {
			sawKeep = true
		}
	}
	if !sawKeep {
		t.Fatal("unrelated env was dropped")
	}
}

func TestServeQuickLive(t *testing.T) {
	if testing.Short() {
		t.Skip("live tunnel disabled in -short")
	}
	if os.Getenv("LQR_LIVE") != "1" {
		t.Skip("set LQR_LIVE=1 to run the live cloudflare test")
	}
	if !CloudflaredAvailable() {
		t.Skip("cloudflared not on PATH")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close() // backend need not listen: URL issuance doesn't dial it

	qt, err := ServeQuick(port)
	if err != nil {
		t.Fatalf("ServeQuick: %v", err)
	}
	defer qt.Stop()
	if qt.URL == "" || findQuickURL(qt.URL) == "" {
		t.Fatalf("bad URL %q", qt.URL)
	}
	if qt.PID <= 0 {
		t.Fatalf("bad pid %d", qt.PID)
	}
	fmt.Println("quick tunnel up:", qt.URL)
}
