package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Actual-Intelligence-LLC/localhosted/internal/state"
	"github.com/Actual-Intelligence-LLC/localhosted/internal/tunnel"
)

func TestJSONRequested(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"--json"}, true},
		{[]string{"-json"}, true},
		{[]string{"--json=true"}, true},
		{[]string{"--json=false"}, false},
		{[]string{"--json=0"}, false},
		{[]string{"--json=FALSE"}, false},
		{[]string{"--json=1"}, true},
		{[]string{"--json", "--json=false"}, false},
		{[]string{"kill", "3000", "--json"}, true},
		{[]string{"--json", "ls"}, true},
		{[]string{"3000"}, false},
	}
	for _, tc := range cases {
		if got := jsonRequested(tc.args); got != tc.want {
			t.Fatalf("jsonRequested(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestIsNumeric(t *testing.T) {
	for _, s := range []string{"0", "3000", "65535", "-1"} {
		if !isNumeric(s) {
			t.Fatalf("isNumeric(%q) = false", s)
		}
	}
	for _, s := range []string{"", "all", "30m", "3e3"} {
		if isNumeric(s) {
			t.Fatalf("isNumeric(%q) = true", s)
		}
	}
}

func TestFrontBackendsMatch(t *testing.T) {
	// frontBackendsMatch checks every handler; offFronts only calls it after
	// confirming the front has exactly one handler.
	cases := []struct {
		name   string
		fronts []tunnel.Mapping
		want   int
		match  bool
		live   string
	}{
		{"match", []tunnel.Mapping{{Front: "443", Proxy: "http://127.0.0.1:3000"}}, 3000, true, ""},
		{"mismatch", []tunnel.Mapping{{Front: "443", Proxy: "http://127.0.0.1:4096"}}, 3000, false, "http://127.0.0.1:4096"},
		{"multi-match", []tunnel.Mapping{{Proxy: "http://127.0.0.1:3000"}, {Proxy: "http://localhost:3000"}}, 3000, true, ""},
		{"multi-mismatch", []tunnel.Mapping{{Proxy: "http://127.0.0.1:3000"}, {Proxy: "http://127.0.0.1:4096"}}, 3000, false, "http://127.0.0.1:4096"},
		{"unix", []tunnel.Mapping{{Proxy: "unix:/run/app.sock"}}, 3000, false, "unix:/run/app.sock"},
		{"bad", []tunnel.Mapping{{Proxy: "::not-a-url"}}, 3000, false, "::not-a-url"},
	}
	for _, tc := range cases {
		match, live := frontBackendsMatch(tc.fronts, tc.want)
		if match != tc.match || live != tc.live {
			t.Fatalf("%s: match=%v live=%q, want %v %q", tc.name, match, live, tc.match, tc.live)
		}
	}
}

func TestFrontHasBackend(t *testing.T) {
	fronts := []tunnel.Mapping{
		{Proxy: "http://127.0.0.1:3000"},
		{Proxy: "http://127.0.0.1:4096"},
	}
	if !frontHasBackend(fronts, 3000) {
		t.Fatal("expected 3000 to be present")
	}
	if frontHasBackend(fronts, 8080) {
		t.Fatal("did not expect 8080")
	}
	if frontHasBackend([]tunnel.Mapping{{Proxy: "unix:/run/app.sock"}}, 3000) {
		t.Fatal("unix handler should not match a TCP port")
	}
}

func TestLANWarnings(t *testing.T) {
	if got := lanWarnings("127.0.0.1", 3000, false); len(got) != 1 || !strings.Contains(got[0], "no password") {
		t.Fatalf("unprotected warnings = %q", got)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if got := lanWarnings("127.0.0.1", port, true); len(got) != 1 || !strings.Contains(got[0], "also answers") {
		t.Fatalf("protected warnings with app = %q", got)
	}
	ln.Close()

	if got := lanWarnings("127.0.0.1", port, true); len(got) != 0 {
		t.Fatalf("protected warnings without app = %q", got)
	}
}

func TestParseArgs(t *testing.T) {
	valid := []struct {
		name string
		raw  []string
		want cliArgs
	}{
		{"flag after port", []string{"3000", "--public"}, cliArgs{portArg: "3000", flagArgs: []string{"--public"}}},
		{"value flag", []string{"--expires", "2h", "3000"}, cliArgs{portArg: "3000", flagArgs: []string{"--expires", "2h"}}},
		{"password stdin", []string{"--password", "-", "3000"}, cliArgs{portArg: "3000", flagArgs: []string{"--password", "-"}}},
		{"via cloudflare", []string{"--via", "cloudflare", "3000"}, cliArgs{portArg: "3000", flagArgs: []string{"--via", "cloudflare"}}},
		{"kill negative port", []string{"kill", "-1"}, cliArgs{subcmd: "kill", subArg: "-1", flagArgs: []string{}}},
		{"kill all json", []string{"kill", "all", "--json"}, cliArgs{subcmd: "kill", subArg: "all", flagArgs: []string{"--json"}}},
		{"double dash", []string{"--", "3000"}, cliArgs{positionals: []string{"3000"}, flagArgs: []string{}}},
	}
	for _, tc := range valid {
		got := parseArgs(tc.raw)
		if got.err != nil {
			t.Fatalf("%s: unexpected error %v", tc.name, got.err)
		}
		if got.portArg != tc.want.portArg || got.subcmd != tc.want.subcmd || got.subArg != tc.want.subArg ||
			!reflect.DeepEqual(got.flagArgs, tc.want.flagArgs) || !reflect.DeepEqual(got.positionals, tc.want.positionals) {
			t.Fatalf("%s: parseArgs(%q) = %+v, want %+v", tc.name, tc.raw, got, tc.want)
		}
	}

	// A dash-prefixed next token is a flag, never a value. Letting flag.Parse see
	// it would swallow it, so parseArgs rejects it up front.
	bad := []struct {
		name string
		raw  []string
	}{
		{"json not swallowed", []string{"--expires", "--json", "3000"}},
		{"password does not eat a flag", []string{"--password", "--lan", "3000"}},
		{"via does not eat a flag", []string{"--via", "--public", "3000"}},
	}
	for _, tc := range bad {
		got := parseArgs(tc.raw)
		if got.err == nil || !strings.Contains(got.err.Error(), "needs an argument") {
			t.Fatalf("%s: parseArgs(%q) err = %v, want a missing-argument error", tc.name, tc.raw, got.err)
		}
	}

	// A bad value before the subcommand must not hide the subcommand, or the
	// JSON error shape is wrong.
	got := parseArgs([]string{"--expires", "--json", "kill", "18300"})
	if got.err == nil || got.subcmd != "kill" || got.subArg != "18300" {
		t.Fatalf("subcommand lost after a bad value: %+v", got)
	}
}

func TestRetryQuickTunnel(t *testing.T) {
	throttled := fmt.Errorf("start: %w", tunnel.ErrQuickTunnelThrottled)

	calls := 0
	qt, err := retryQuickTunnel(3000, []time.Duration{0, 0}, func(int) (*tunnel.QuickTunnel, error) {
		calls++
		if calls < 3 {
			return nil, throttled
		}
		return &tunnel.QuickTunnel{URL: "https://x.trycloudflare.com"}, nil
	})
	if err != nil || calls != 3 || qt == nil || qt.URL == "" {
		t.Fatalf("retry until success: calls=%d qt=%v err=%v", calls, qt, err)
	}

	calls = 0
	_, err = retryQuickTunnel(3000, []time.Duration{0, 0}, func(int) (*tunnel.QuickTunnel, error) {
		calls++
		return nil, errors.New("boom")
	})
	if err == nil || calls != 1 {
		t.Fatalf("non-throttle retried: calls=%d err=%v", calls, err)
	}

	calls = 0
	_, err = retryQuickTunnel(3000, []time.Duration{0, 0}, func(int) (*tunnel.QuickTunnel, error) {
		calls++
		return nil, throttled
	})
	if !errors.Is(err, tunnel.ErrQuickTunnelThrottled) || calls != 3 {
		t.Fatalf("exhausted: calls=%d err=%v", calls, err)
	}
}

func TestResolvePassword(t *testing.T) {
	t.Setenv("LQR_PASSWORD", "envsecret")

	if pw, err := resolvePassword("flagsecret", true); err != nil || pw != "flagsecret" {
		t.Fatalf("explicit flag: %q err=%v", pw, err)
	}
	if pw, err := resolvePassword("", true); err != nil || pw != "" {
		t.Fatalf("explicit empty flag must override the env: %q err=%v", pw, err)
	}
	if pw, err := resolvePassword("", false); err != nil || pw != "envsecret" {
		t.Fatalf("env fallback: %q err=%v", pw, err)
	}
}

func TestResolvePort(t *testing.T) {
	live, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	port := live.Addr().(*net.TCPAddr).Port
	if got, err := resolvePort(strconv.Itoa(port)); err != nil || got != port {
		t.Fatalf("live port: got %d err=%v", got, err)
	}

	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := dead.Addr().(*net.TCPAddr).Port
	dead.Close()
	if _, err := resolvePort(strconv.Itoa(closed)); err == nil {
		t.Fatalf("closed port %d accepted", closed)
	}
}

func TestChoosePublic(t *testing.T) {
	funnelErr := errors.New("funnel not allowed")
	cases := []struct {
		name        string
		via         string
		tailscaleUp bool
		cloudflared bool
		funnelErr   error
		cloudflare  bool
		wantsErr    bool
		errHas      string
	}{
		{"funnel works", "", true, false, nil, false, false, ""},
		{"funnel works, cloudflared too", "", true, true, nil, false, false, ""},
		{"funnel fails, cloudflared present", "", true, true, funnelErr, true, false, ""},
		{"funnel fails, no cloudflared", "", true, false, funnelErr, false, true, "funnel failed"},
		{"no tailscale, cloudflared present", "", false, true, nil, true, false, ""},
		{"neither transport", "", false, false, nil, false, true, "--lan"},

		{"forced tailscale", "tailscale", true, true, nil, false, false, ""},
		{"forced tailscale, down", "tailscale", false, true, nil, false, true, "--via cloudflare"},
		{"forced tailscale, funnel fails", "tailscale", true, true, funnelErr, false, true, "Funnel for this node"},
		{"forced cloudflare", "cloudflare", false, true, nil, true, false, ""},
		{"forced cloudflare, tailscale running", "cloudflare", true, true, nil, true, false, ""},
		{"forced cloudflare, missing binary", "cloudflare", false, false, nil, false, true, "cloudflared"},
	}
	for _, tc := range cases {
		cloudflare, err := choosePublic(tc.via, tc.tailscaleUp, tc.cloudflared, tc.funnelErr)
		if (err != nil) != tc.wantsErr || cloudflare != tc.cloudflare {
			t.Fatalf("%s: cloudflare=%v err=%v", tc.name, cloudflare, err)
		}
		if tc.errHas != "" && !strings.Contains(err.Error(), tc.errHas) {
			t.Fatalf("%s: error %q does not mention %q", tc.name, err, tc.errHas)
		}
		if tc.funnelErr != nil && err != nil && !strings.Contains(err.Error(), tc.funnelErr.Error()) {
			t.Fatalf("%s: error lost the funnel failure: %v", tc.name, err)
		}
	}
}

// testPort returns a closed port, or a live one when live is true.
func testPort(t *testing.T, live bool) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if !live {
		ln.Close()
		return port
	}
	t.Cleanup(func() { ln.Close() })
	return port
}

func TestLive(t *testing.T) {
	up := testPort(t, true)
	down := testPort(t, false)
	maps := []tunnel.Mapping{{Front: "443", Proxy: "http://127.0.0.1:" + strconv.Itoa(up)}}

	cases := []struct {
		name      string
		entry     state.Entry
		maps      []tunnel.Mapping
		mapsKnown bool
		want      string
	}{
		{"lan live", state.Entry{Port: 3000, Transport: "lan", ProxyPort: up, OwnerPID: os.Getpid()}, nil, false, "live"},
		{"lan stale", state.Entry{Port: 3000, Transport: "lan", ProxyPort: down, OwnerPID: os.Getpid()}, nil, false, "stale (port closed)"},
		{"lan supervisor gone", state.Entry{Port: 3000, Transport: "lan", ProxyPort: up, OwnerPID: 1 << 30}, nil, false, "stale (process gone)"},
		{"pending live", state.Entry{Port: 3000, Transport: "pending", OwnerPID: os.Getpid()}, nil, false, "starting"},
		{"pending dead", state.Entry{Port: 3000, Transport: "pending", OwnerPID: 1 << 30}, nil, false, "stale (start died)"},
		{"cloudflare no pid", state.Entry{Port: up, Transport: "cloudflare"}, nil, false, "unknown (no tunnel pid)"},
		{"cloudflare pid gone", state.Entry{Port: up, Transport: "cloudflare", PID: 1 << 30}, nil, false, "stale (tunnel process gone)"},
		{"bad transport", state.Entry{Port: 3000, Transport: "bogus"}, nil, true, "unknown (bad transport)"},
		{"serve unknown", state.Entry{Port: 3000, Transport: "serve"}, nil, false, "unknown (tailscale unavailable)"},
		{"serve live", state.Entry{Port: up, Transport: "serve", Front: "443"}, maps, true, "live"},
		{"serve wrong front", state.Entry{Port: up, Transport: "serve", Front: "9443"}, maps, true, "stale (mapping gone)"},
		{"serve via proxy live", state.Entry{Port: 3000, Transport: "serve", ProxyPort: up}, maps, true, "live"},
		{"serve proxy closed", state.Entry{Port: 3000, Transport: "serve", ProxyPort: down}, maps, true, "stale (proxy closed)"},
		{"serve mapping gone", state.Entry{Port: 3000, Transport: "serve"}, maps, true, "stale (mapping gone)"},
	}
	for _, tc := range cases {
		if got := live(tc.entry, tc.maps, tc.mapsKnown); got != tc.want {
			t.Fatalf("%s: live() = %q, want %q", tc.name, got, tc.want)
		}
	}
}
