package proxy

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"
)

// Start runs an auth reverse-proxy in front of localhost:targetPort.
// It always binds 127.0.0.1 (+ best-effort ::1); extraIPs (e.g. the LAN IP
// for tier 4/5) add listeners on the same port. Port is picked from the
// first bind, so all listeners share it.
// Empty password = open proxy (still useful as a stable front for expiry).
// Non-empty password: any username accepted, password must match exactly;
// failures get 401 + WWW-Authenticate so browsers/phones show a login prompt.
// proto is what upstream is told about the public scheme ("https" behind a
// tunnel, "http" on a LAN).
func Start(targetPort int, password, proto string, extraIPs ...string) (proxyPort int, stop func(), err error) {
	if proto == "" {
		proto = "http"
	}
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort("localhost", strconv.Itoa(targetPort))}
	rp := httputil.NewSingleHostReverseProxy(target)
	// the stdlib director rewrites URL.Host but leaves Host as the client's:
	// dev servers that validate Host (vite, webpack, django, rails) reject it.
	director := rp.Director
	rp.Director = func(r *http.Request) {
		director(r)
		r.Host = target.Host
	}

	forwarded := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-Forwarded-Proto", proto)
		// the proxy owns the forwarded host: a client-supplied value would let
		// an app that trusts it generate attacker-chosen absolute URLs.
		r.Header.Set("X-Forwarded-Host", r.Host)
		r.Header.Del("Forwarded") // lqr never emits it; drop spoofed values
		rp.ServeHTTP(w, r)
	})

	var h http.Handler = forwarded
	if password != "" {
		want := sha256.Sum256([]byte(password))
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, pass, ok := r.BasicAuth()
			got := sha256.Sum256([]byte(pass))
			if !ok || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="lqr"`)
				http.Error(w, "lqr: password required", http.StatusUnauthorized)
				return
			}
			// the credential is lqr's, not the app's: never forward it to
			// the upstream so it cannot land in the app's access log.
			r.Header.Del("Authorization")
			forwarded.ServeHTTP(w, r)
		})
	}

	first, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", "0"))
	if err != nil {
		return 0, nil, fmt.Errorf("proxy listen 127.0.0.1: %w", err)
	}
	port := first.Addr().(*net.TCPAddr).Port
	listeners := []net.Listener{first}

	rest := append([]string{"::1"}, extraIPs...)
	for _, ip := range rest {
		ln, err := net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
		if err != nil {
			if ip == "::1" {
				continue
			}
			for _, l := range listeners {
				l.Close()
			}
			return 0, nil, fmt.Errorf("proxy listen %s: %w", ip, err)
		}
		listeners = append(listeners, ln)
	}

	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	for _, ln := range listeners {
		go srv.Serve(ln) // ponytail: Serve errs only on Close, handled by stop
	}
	return port, func() { srv.Close() }, nil
}
