package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// DefaultFront is the https front that `tailscale serve/funnel --bg <port>`
// creates. lqr always uses it and records it literally.
const DefaultFront = "443"

// cliTimeout bounds the short-lived tailscale calls so a wedged CLI cannot hang
// lqr with no output. These are local daemon calls, so 15s is already generous.
// The long-lived cloudflared child is not bounded.
const cliTimeout = 15 * time.Second

// command builds an exec.Cmd without LQR_PASSWORD in the environment, so the
// secret is not exposed to tailscale/cloudflared in /proc/<pid>/environ.
func command(name string, args ...string) *exec.Cmd {
	return withoutPasswordEnv(exec.Command(name, args...))
}

func commandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	c := withoutPasswordEnv(exec.CommandContext(ctx, name, args...))
	// A wrapper-shaped CLI (a .bat/.cmd shim that forks) can leave a
	// grandchild holding the output pipe, which would make Output block past
	// the context deadline. WaitDelay bounds that wait.
	c.WaitDelay = 2 * time.Second
	return c
}

func withoutPasswordEnv(c *exec.Cmd) *exec.Cmd {
	env := os.Environ()
	kept := env[:0]
	for _, kv := range env {
		// Windows env names are case-insensitive, and os.Getenv resolves any
		// casing, so match the key case-insensitively too.
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "LQR_PASSWORD") {
			continue
		}
		kept = append(kept, kv)
	}
	c.Env = kept
	return c
}

// output runs a bounded command and returns its stdout.
func output(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	return commandContext(ctx, name, args...).Output()
}

// combinedOutput runs a bounded command and returns stdout+stderr.
func combinedOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	return commandContext(ctx, name, args...).CombinedOutput()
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
	out, err := output(tailscaleBinary(), "status", "--json")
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
// http://<lan-ip>:proxy-port. The caller supplies the IP so the proxy binds to
// the same interface the link points at. lqr's proxy is the LAN listener, so
// a loopback-only app works; without a password the proxy is open to the LAN.
func ServeLAN(ip string, port int) string {
	return "http://" + ip + ":" + strconv.Itoa(port)
}

// ServePrivate maps https://<tailnet-name>[:front]/ -> http://localhost:port on
// the given https front. Persists in tailscaled config, survives reboots
// (v1.104+ CLI).
func ServePrivate(port int, front string) (string, error) {
	out, err := combinedOutput(tailscaleBinary(), "serve", "--https="+front, "--bg", fmt.Sprintf("%d", port))
	if err != nil {
		return "", fmt.Errorf("tailscale serve on :%s failed: %v: %s", front, err, string(out))
	}
	name, err := tailnetName()
	if err != nil {
		OffFront(front)
		return "", fmt.Errorf("serve is set but the tailnet name could not be read: %v; mapping rolled back - run `tailscale status`", err)
	}
	return frontURL(name, front), nil
}

// ServePublic exposes port on the public internet via tailscale funnel on the
// given https front. Same hostname, reachable without Tailscale.
func ServePublic(port int, front string) (string, error) {
	out, err := combinedOutput(tailscaleBinary(), "funnel", "--https="+front, "--bg", fmt.Sprintf("%d", port))
	if err != nil {
		return "", fmt.Errorf("tailscale funnel on :%s failed: %v: %s", front, err, string(out))
	}
	name, err := tailnetName()
	if err != nil {
		OffFront(front)
		return "", fmt.Errorf("funnel is set but the tailnet name could not be read: %v; mapping rolled back - run `tailscale status`", err)
	}
	return frontURL(name, front), nil
}

// frontURL keeps the default front port-free (https://host) and names any
// other front explicitly (https://host:8443).
func frontURL(name, front string) string {
	if front == DefaultFront {
		return "https://" + name
	}
	return "https://" + name + ":" + front
}

func tailnetName() (string, error) {
	out, err := output(tailscaleBinary(), "status", "--json")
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

// Mapping is one tailscale serve/funnel handler -> backend. Proxy is empty for a
// handler lqr cannot proxy (static files, a path, a unix socket); the front is
// still occupied and must not be allocated.
type Mapping struct {
	Front  string // https front port, e.g. "443"
	Proxy  string // backend target, e.g. "http://127.0.0.1:3000"; may be empty
	Funnel bool   // funnel enabled on this front
}

// Mappings lists live tailscale serve/funnel mappings.
func Mappings() ([]Mapping, error) {
	out, err := combinedOutput(tailscaleBinary(), "serve", "status", "--json")
	if err != nil {
		// Older CLIs exit non-zero when nothing is configured; that is not
		// an error for our purposes.
		if strings.Contains(strings.ToLower(string(out)), "no serve config") {
			return nil, nil
		}
		return nil, fmt.Errorf("tailscale serve status: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return parseMappings(out)
}

func parseMappings(out []byte) ([]Mapping, error) {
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
			// Handlers without a Proxy (static files, paths, unix sockets)
			// still occupy the front. Record the front so allocation skips it.
			maps = append(maps, Mapping{Front: front, Proxy: h.Proxy, Funnel: funnel})
		}
	}
	return maps, nil
}

// dynamicFrontBase is the first front lqr scans once the preferred private
// fronts are taken. Private serve accepts any https port; funnel does not, so
// only private allocation scans past its preferred list.
const dynamicFrontBase = 20000

// FrontCandidates lists the https fronts lqr prefers, first choice first. These
// stay fixed so existing links keep their ports. Funnel (public) only accepts
// 443, 8443, and 10000; serve accepts any port and scans upward from
// dynamicFrontBase after these.
func FrontCandidates(funnel bool) []string {
	if funnel {
		return []string{"443", "8443", "10000"}
	}
	return []string{"443", "8443", "9443", "10443", "12443"}
}

// AllocateFront returns the first candidate front with no handler. Private
// allocation falls back to the lowest free front from dynamicFrontBase upward.
// Callers hold the setup lock, so two lqr starts cannot pick the same free
// front.
func AllocateFront(maps []Mapping, funnel bool) (string, error) {
	used := make(map[string]bool, len(maps))
	for _, m := range maps {
		used[m.Front] = true
	}
	for _, f := range FrontCandidates(funnel) {
		if !used[f] {
			return f, nil
		}
	}
	if funnel {
		return "", fmt.Errorf("no free tailscale funnel front (tried 443, 8443, 10000); run `lqr kill <port>` or check `tailscale serve status`")
	}
	for port := dynamicFrontBase; port <= 65535; port++ {
		f := strconv.Itoa(port)
		if !used[f] {
			return f, nil
		}
	}
	return "", fmt.Errorf("no free tailscale front (tried 443, 8443, 9443, 10443, 12443, then %d-65535); run `lqr kill <port>` or check `tailscale serve status`", dynamicFrontBase)
}

// OffFront removes one tailscale https front. Runs funnel-off then
// serve-off; only fails if both fail.
func OffFront(front string) error {
	off1, err1 := combinedOutput(tailscaleBinary(), "funnel", "--https="+front, "off")
	off2, err2 := combinedOutput(tailscaleBinary(), "serve", "--https="+front, "off")
	if err1 != nil && err2 != nil {
		return fmt.Errorf("funnel off: %v: %s; serve off: %v: %s", err1, string(off1), err2, string(off2))
	}
	return nil
}
