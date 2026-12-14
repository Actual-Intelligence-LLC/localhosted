package proxy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
)

func TestAuthProxyStripsCredentialAndSetsProto(t *testing.T) {
	var gotProto, gotHost, gotAuth, gotForwarded string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotProto = r.Header.Get("X-Forwarded-Proto")
		gotHost = r.Header.Get("X-Forwarded-Host")
		gotAuth = r.Header.Get("Authorization")
		gotForwarded = r.Header.Get("Forwarded")
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	u, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	target, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	port, stop, err := Start(target, "secret", "https")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	base := fmt.Sprintf("http://127.0.0.1:%d/", port)

	resp, err := http.Get(base)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: got %d want 401", resp.StatusCode)
	}

	req, err := http.NewRequest(http.MethodGet, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("lqr", "secret")
	req.Header.Set("X-Forwarded-Host", "evil.example")
	req.Header.Set("Forwarded", "for=evil.example")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated: got %d want 200", resp.StatusCode)
	}
	if gotProto != "https" {
		t.Fatalf("X-Forwarded-Proto = %q", gotProto)
	}
	if gotHost == "" {
		t.Fatal("X-Forwarded-Host not set")
	}
	if gotHost == "evil.example" {
		t.Fatal("client controlled X-Forwarded-Host")
	}
	if gotForwarded != "" {
		t.Fatalf("Forwarded header not stripped: %q", gotForwarded)
	}
	if gotAuth != "" {
		t.Fatalf("Authorization leaked upstream: %q", gotAuth)
	}
}

func TestUpstreamHostIsTargetHost(t *testing.T) {
	// a backend that pins Host behaves like vite's allowedHosts / django's
	// ALLOWED_HOSTS: it 403s anything that is not localhost:<appPort>.
	seen := make(chan string, 8)
	var expected atomic.Value
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Host
		if r.Host != expected.Load().(string) {
			http.Error(w, "host not allowed: "+r.Host, http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	u, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	appPort, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	want := "localhost:" + u.Port()
	expected.Store(want)

	for _, tc := range []struct {
		name string
		pass string
	}{
		{"open", ""},
		{"password", "secret"},
	} {
		proxyPort, stop, err := Start(appPort, tc.pass, "https")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", proxyPort), nil)
		if err != nil {
			stop()
			t.Fatal(err)
		}
		if tc.pass != "" {
			req.SetBasicAuth("lqr", tc.pass)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			stop()
			t.Fatalf("%s: %v", tc.name, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		stop()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: got %d (%s)", tc.name, resp.StatusCode, body)
		}
		if got := <-seen; got != want {
			t.Fatalf("%s: upstream Host = %q, want %q", tc.name, got, want)
		}
	}
}
