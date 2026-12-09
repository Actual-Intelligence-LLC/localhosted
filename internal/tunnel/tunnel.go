package tunnel

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// DefaultFront is the https front that `tailscale serve/funnel --bg <port>`
// creates. lqr always uses it and records it literally.
const DefaultFront = "443"

// command builds an exec.Cmd without LQR_PASSWORD in the environment, so the
// secret is not exposed to tailscale/cloudflared in /proc/<pid>/environ.
func command(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	env := os.Environ()
	kept := env[:0]
	for _, kv := range env {
		if strings.HasPrefix(kv, "LQR_PASSWORD=") {
			continue
		}
		kept = append(kept, kv)
	}
	c.Env = kept
	return c
}

type statusSelf struct {
	DNSName string `json:"DNSName"`
}

type statusOut struct {
	Self statusSelf `json:"Self"`
}

func EnsureTailscale() error {
	if _, ok := lookupBinary("tailscale", tailscaleCandidates()); !ok {
		return fmt.Errorf("tailscale not found in PATH or known install locations (install Tailscale Desktop + enable CLI)")
	}
	return nil
}

// Up reports whether tailscale is logged in and responsive.
// PATH-present is not enough; `tailscale status` must succeed.
func Up() bool {
	cmd := command(tailscaleBinary(), "status", "--json")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	var s statusOut
	if err := json.Unmarshal(out, &s); err != nil {
		return false
	}
	return s.Self.DNSName != ""
}

// ServeLAN is tier 4/5: no tailscale, no cloudflare, just
// http://<lan-ip>:port. The caller supplies the IP so the proxy binds to the
// same interface the link points at. Without --password the app must listen
// on LAN or 0.0.0.0; with --password the proxy is the LAN listener and can
// front a loopback-only app.
func ServeLAN(ip string, port int) string {
	return "http://" + ip + ":" + strconv.Itoa(port)
}

// ServePrivate maps https://<tailnet-name>/ -> http://localhost:port
// Persists in tailscaled config, survives reboots (v1.104+ CLI).
func ServePrivate(port int) (string, error) {
	cmd := command(tailscaleBinary(), "serve", "--bg", fmt.Sprintf("%d", port))
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("tailscale serve failed: %v: %s", err, string(out))
	}
	name, err := tailnetName()
	if err != nil {
		OffFront(DefaultFront)
		return "", fmt.Errorf("serve is set but the tailnet name could not be read: %v; mapping rolled back — run `tailscale status`", err)
	}
	return "https://" + name, nil
}

// ServePublic exposes port on the public internet via tailscale funnel.
// Same hostname, reachable without Tailscale (survives Private Relay etc).
func ServePublic(port int) (string, error) {
	cmd := command(tailscaleBinary(), "funnel", "--bg", fmt.Sprintf("%d", port))
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("tailscale funnel failed: %v: %s", err, string(out))
	}
	name, err := tailnetName()
	if err != nil {
		OffFront(DefaultFront)
		return "", fmt.Errorf("funnel is set but the tailnet name could not be read: %v; mapping rolled back — run `tailscale status`", err)
	}
	return "https://" + name, nil
}

func tailnetName() (string, error) {
	cmd := command(tailscaleBinary(), "status", "--json")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	var s statusOut
	if err := json.Unmarshal(out, &s); err != nil {
		return "", err
	}
	if s.Self.DNSName == "" {
		return "", fmt.Errorf("empty DNSName")
	}
	// DNSName comes back with trailing dot: host.tail.ts.net.
	name := s.Self.DNSName
	if len(name) > 0 && name[len(name)-1] == '.' {
		name = name[:len(name)-1]
	}
	return name, nil
}

// Mapping is one tailscale serve/funnel front port -> backend.
type Mapping struct {
	Front  string // https front port, e.g. "443"
	Proxy  string // backend target, e.g. "http://127.0.0.1:3000"
	Funnel bool   // funnel enabled on this front
}

// Mappings lists live tailscale serve/funnel mappings.
func Mappings() ([]Mapping, error) {
	out, err := command(tailscaleBinary(), "serve", "status", "--json").CombinedOutput()
	if err != nil {
		// Older CLIs exit non-zero when nothing is configured; that is not
		// an error for our purposes.
		if strings.Contains(strings.ToLower(string(out)), "no serve config") {
			return nil, nil
		}
		return nil, fmt.Errorf("tailscale serve status: %w: %s", err, strings.TrimSpace(string(out)))
	}
	var s struct {
		Web map[string]struct {
			Handlers map[string]struct {
				Proxy string `json:"Proxy"`
			} `json:"Handlers"`
		} `json:"Web"`
		AllowFunnel map[string]bool `json:"AllowFunnel"`
	}
	if err := json.Unmarshal(out, &s); err != nil {
		return nil, err
	}
	var maps []Mapping
	for host, web := range s.Web {
		_, funnel := s.AllowFunnel[host]
		front := DefaultFront // tailscale serve/funnel default https front
		if i := strings.LastIndex(host, ":"); i >= 0 {
			front = host[i+1:]
		}
		for _, h := range web.Handlers {
			if h.Proxy == "" {
				continue
			}
			maps = append(maps, Mapping{Front: front, Proxy: h.Proxy, Funnel: funnel})
		}
	}
	return maps, nil
}

// FrontConflict reports whether tailscale's default https front (:443)
// already proxies a different backend. lqr must not silently take over an
// existing serve/funnel mapping.
func FrontConflict(backendPort int) error {
	maps, err := Mappings()
	if err != nil {
		return fmt.Errorf("cannot verify tailscale :443 before exposing: %w", err)
	}
	want := strconv.Itoa(backendPort)
	for _, m := range maps {
		if m.Front != DefaultFront {
			continue
		}
		u, err := url.Parse(m.Proxy)
		if err != nil {
			continue
		}
		if u.Port() != want {
			return fmt.Errorf("tailscale https :443 already serves %s; free that front first (`tailscale serve --https=443 off`) or rerun with --lan", m.Proxy)
		}
	}
	return nil
}

// FrontsForPort finds live tailscale fronts proxying to appPort.
func FrontsForPort(appPort int) ([]Mapping, error) {
	maps, err := Mappings()
	if err != nil {
		return nil, err
	}
	want := strconv.Itoa(appPort)
	var out []Mapping
	for _, m := range maps {
		u, err := url.Parse(m.Proxy)
		if err != nil {
			continue
		}
		if u.Port() == want {
			out = append(out, m)
		}
	}
	return out, nil
}

// OffFront removes one tailscale https front. Runs funnel-off then
// serve-off; only fails if both fail.
func OffFront(front string) error {
	off1, err1 := command(tailscaleBinary(), "funnel", "--https="+front, "off").CombinedOutput()
	off2, err2 := command(tailscaleBinary(), "serve", "--https="+front, "off").CombinedOutput()
	if err1 != nil && err2 != nil {
		return fmt.Errorf("funnel off: %v: %s; serve off: %v: %s", err1, string(off1), err2, string(off2))
	}
	return nil
}
