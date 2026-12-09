package main

import (
	"net"
	"strings"
	"testing"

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
