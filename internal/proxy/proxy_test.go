package proxy

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestAuthProxyStripsCredentialAndSetsProto(t *testing.T) {
	var gotProto, gotHost, gotAuth string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotProto = r.Header.Get("X-Forwarded-Proto")
		gotHost = r.Header.Get("X-Forwarded-Host")
		gotAuth = r.Header.Get("Authorization")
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
	if gotAuth != "" {
		t.Fatalf("Authorization leaked upstream: %q", gotAuth)
	}
}
