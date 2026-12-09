package display

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestExposureJSONShape(t *testing.T) {
	ts := time.Date(2026, 11, 26, 20, 4, 0, 0, time.UTC)
	var b strings.Builder
	if err := Encode(&b, Exposure{
		URL:       "https://abc.tail.ts.net/",
		QRURL:     "https://lqr:p%40ss@abc.tail.ts.net/",
		Port:      3002,
		Transport: "funnel",
		Protected: true,
		ExpiresAt: &ts,
		Errors:    []string{"this is a public IP address"},
	}); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"url", "qr_url", "port", "transport", "protected", "expires_at", "errors"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("missing key %q in %s", k, b.String())
		}
	}
	if strings.Count(strings.TrimSpace(b.String()), "\n") != 0 {
		t.Fatalf("not single-line: %q", b.String())
	}
}

func TestExposureJSONOmitsEmpty(t *testing.T) {
	var b strings.Builder
	if err := Encode(&b, Exposure{URL: "http://10.0.0.5:3001/", Port: 3001, Transport: "lan"}); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	if strings.Contains(s, "qr_url") || strings.Contains(s, "expires_at") || strings.Contains(s, "errors") {
		t.Fatalf("empty fields not omitted: %q", s)
	}
}

func TestExposureJSONNoHTMLEscape(t *testing.T) {
	var b strings.Builder
	if err := Encode(&b, Exposure{URL: "https://abc.tail.ts.net/", QRURL: "https://lqr:a&b@abc.tail.ts.net/"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "\\u0026") {
		t.Fatalf("html-escaped: %q", b.String())
	}
}

func TestListJSONShape(t *testing.T) {
	ts := time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)
	var b strings.Builder
	if err := Encode(&b, ListResult{
		Exposures: []ListEntry{{
			Port:      3000,
			Transport: "serve",
			URL:       "https://abc.tail.ts.net",
			Created:   ts,
			Protected: true,
			Status:    "live",
		}},
		Errors: []string{"state unreadable"},
	}); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"exposures", "errors"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("missing key %q in %s", k, b.String())
		}
	}
}

func TestListEmptyIsArray(t *testing.T) {
	var b strings.Builder
	if err := Encode(&b, ListResult{Exposures: []ListEntry{}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"exposures":[]`) {
		t.Fatalf("empty list is not an array: %q", b.String())
	}
}

func TestKillJSONShape(t *testing.T) {
	var b strings.Builder
	if err := Encode(&b, KillResult{Port: 3000, Transport: "serve", Removed: 1}); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"port", "transport", "removed"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("missing key %q in %s", k, b.String())
		}
	}
}

func TestKillAllJSONOmitsPort(t *testing.T) {
	var b strings.Builder
	if err := Encode(&b, KillResult{Removed: 2}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), `"port"`) || strings.Contains(b.String(), `"transport"`) {
		t.Fatalf("kill-all should omit port/transport: %q", b.String())
	}
}

func TestVersionJSONShape(t *testing.T) {
	var b strings.Builder
	if err := Encode(&b, VersionInfo{Version: "0.2.0", Commit: "abc", Built: "2026-12-07"}); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(b.String()), &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "commit", "built"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("missing key %q in %s", k, b.String())
		}
	}
}
