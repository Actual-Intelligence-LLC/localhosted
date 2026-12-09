package tunnel

import (
	"fmt"
	"net"
	"os"
	"testing"
)

func TestFindQuickURL(t *testing.T) {
	lines := map[string]string{
		"|  https://random-words-here.trycloudflare.com  |":            "https://random-words-here.trycloudflare.com",
		"2026-12-06T10:00:00Z INF + https://abc-123.trycloudflare.com": "https://abc-123.trycloudflare.com",
		"2026-12-06T10:00:00Z INF Starting tunnel":                     "",
		"":                     "",
		"https://example.com/": "",
	}
	for line, want := range lines {
		if got := findQuickURL(line); got != want {
			t.Fatalf("line %q: got %q want %q", line, got, want)
		}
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
