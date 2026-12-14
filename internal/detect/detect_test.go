package detect

import (
	"net"
	"strconv"
	"testing"
)

func livePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

func closedPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func TestParsePort(t *testing.T) {
	port := livePort(t)
	got, err := ParsePort(strconv.Itoa(port))
	if err != nil || got != port {
		t.Fatalf("live port %d: got %d err=%v", port, got, err)
	}

	dead := closedPort(t)
	if _, err := ParsePort(strconv.Itoa(dead)); err == nil {
		t.Fatalf("closed port %d reported as open", dead)
	}

	for _, arg := range []string{"", "abc", "0", "65536", "-1"} {
		if _, err := ParsePort(arg); err == nil {
			t.Fatalf("ParsePort(%q) = nil error", arg)
		}
	}
}

func TestIsPrivate(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"10.0.0.1", true},
		{"10.255.255.254", true},
		{"172.16.0.1", true},
		{"172.31.255.254", true},
		{"192.168.1.20", true},
		{"172.15.0.1", false},
		{"172.32.0.1", false},
		{"192.169.0.1", false},
		{"8.8.8.8", false},
		{"100.64.0.1", false},
		{"::1", false},
		{"fd00::1", false},
		{"not-an-ip", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsPrivate(tc.ip); got != tc.want {
			t.Fatalf("IsPrivate(%q) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestOpenOn(t *testing.T) {
	port := livePort(t)
	if !OpenOn("127.0.0.1", port) {
		t.Fatalf("OpenOn(127.0.0.1, %d) = false", port)
	}
	if OpenOn("127.0.0.1", closedPort(t)) {
		t.Fatal("OpenOn(closed port) = true")
	}
}
