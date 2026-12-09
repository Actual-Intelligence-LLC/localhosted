package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Actual-Intelligence-LLC/localhosted/internal/detect"
	"github.com/Actual-Intelligence-LLC/localhosted/internal/display"
	"github.com/Actual-Intelligence-LLC/localhosted/internal/notice"
	"github.com/Actual-Intelligence-LLC/localhosted/internal/proc"
	"github.com/Actual-Intelligence-LLC/localhosted/internal/proxy"
	"github.com/Actual-Intelligence-LLC/localhosted/internal/state"
	"github.com/Actual-Intelligence-LLC/localhosted/internal/tunnel"
	"golang.org/x/term"
)

// release values, injected by goreleaser ldflags. `go run` builds print dev.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

var (
	jsonMode        bool
	result          display.Exposure
	emittedWarnings int
)

func main() {
	jsonMode = jsonRequested(os.Args[1:])
	notice.Reset()
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	flag.CommandLine.SetOutput(os.Stderr)

	private := flag.Bool("private", false, "tailnet-only via tailscale serve (default when tailscale is up)")
	public := flag.Bool("public", false, "public internet via tailscale funnel or cloudflare (needs an explicit port)")
	lan := flag.Bool("lan", false, "force LAN mode (wifi + link, no tailscale)")
	expiresFlag := flag.String("expires", "", "auto-teardown after e.g. 30m, 8h (default 8h on public, none otherwise; 0 disables)")
	password := flag.String("password", "", "protect link with a password (use - to read stdin, or set LQR_PASSWORD)")
	color := flag.Bool("color", false, "randomize QR background color (light, scannable; tty only)")
	jsonOut := flag.Bool("json", false, "print result as one JSON object, suppress human output")
	showVersion := flag.Bool("version", false, "print version and exit")

	// go flag stops at the first positional, so `lqr 3000 --private`
	// would silently ignore the flag. Split subcommands, the port, and
	// positionals from flags, then parse only the flags.
	raw := os.Args[1:]
	var portArg, subcmd, subArg string
	var positionals []string
	flagArgs := make([]string, 0, len(raw))
	valueFlags := map[string]bool{"password": true, "expires": true}
	for i := 0; i < len(raw); i++ {
		a := raw[i]
		if a == "--" {
			positionals = append(positionals, raw[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") {
			switch {
			case subcmd == "" && (a == "ls" || a == "kill"):
				subcmd = a
			case subcmd == "kill" && subArg == "" && (a == "all" || isNumeric(a)):
				subArg = a
			case subcmd == "" && portArg == "" && isNumeric(a):
				portArg = a
			default:
				positionals = append(positionals, a)
			}
			continue
		}
		flagArgs = append(flagArgs, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue // value is attached
		}
		if valueFlags[name] && i+1 < len(raw) {
			i++
			flagArgs = append(flagArgs, raw[i])
		}
	}
	if err := flag.CommandLine.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		if jsonMode {
			msg := err.Error()
			switch subcmd {
			case "kill":
				display.PrintJSON(display.KillResult{Errors: []string{msg}})
			case "ls":
				display.PrintJSON(display.ListResult{Exposures: []display.ListEntry{}, Errors: []string{msg}})
			default:
				result.Errors = []string{msg}
				display.PrintJSON(result)
			}
		}
		os.Exit(2)
	}
	// The raw scan above is only for errors before parsing; after a successful
	// parse, the actual flag decides the output mode.
	jsonMode = *jsonOut
	if *showVersion {
		if jsonMode {
			display.PrintJSON(display.VersionInfo{Version: version, Commit: commit, Built: date})
		} else {
			fmt.Printf("lqr %s (commit %s, built %s)\n", version, commit, date)
		}
		return
	}

	if len(positionals) > 0 {
		msg := fmt.Sprintf("unexpected argument %q", positionals[0])
		switch subcmd {
		case "kill":
			fatalKill(msg, 1)
		case "ls":
			fatalList(msg, 1)
		default:
			fatal(msg, 1)
		}
	}
	switch subcmd {
	case "ls":
		if portArg != "" {
			fatalList(fmt.Sprintf("unexpected argument %q", portArg), 1)
		}
		runLs()
		return
	case "kill":
		runKill(subArg, portArg)
		return
	}

	modes := 0
	for _, on := range []bool{*private, *public, *lan} {
		if on {
			modes++
		}
	}
	if modes > 1 {
		fatal("choose one of --private, --public, --lan", 1)
	}
	if portArg == "" && *public {
		fatal("--public needs an explicit port (lqr 3000 --public); refusing to publish an auto-detected service", 1)
	}

	passwordSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "password" {
			passwordSet = true
		}
	})

	port, err := resolvePort(portArg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "usage: lqr [flags] [port] | lqr ls | lqr kill [port|all]  (flags before or after port)")
		fatal(err.Error(), 1)
	}
	result.Port = port

	// validate --expires before any side effects (mapping/proxy leak otherwise).
	expSet := false
	var expOverride time.Duration
	if *expiresFlag != "" {
		d, err := time.ParseDuration(*expiresFlag)
		if err != nil || d < 0 {
			fatal(fmt.Sprintf("invalid --expires %q (try 30m, 8h, or 0 to disable)", *expiresFlag), 1)
		}
		expOverride, expSet = d, true
	}

	pw, err := resolvePassword(*password, passwordSet)
	if err != nil {
		fatal(err.Error(), 1)
	}
	result.Protected = pw != ""

	var url string
	transport := ""
	exposePort := port
	front := ""
	tunnelPID := 0
	var stopProxy func()
	var stopTunnel func()
	var tunnelDone <-chan struct{}
	fail := func(format string, args ...any) {
		if stopTunnel != nil {
			stopTunnel()
		}
		if stopProxy != nil {
			stopProxy()
		}
		fatal(fmt.Sprintf(format, args...), 1)
	}
	startProxy := func(listenExtra ...string) {
		proto := "https"
		if transport == "lan" {
			proto = "http"
		}
		var err error
		exposePort, stopProxy, err = proxy.Start(port, pw, proto, listenExtra...)
		if err != nil {
			fail("proxy: %v", err)
		}
	}
	setFront := func() { front = tunnel.DefaultFront }

	// replacing an exposure means cleaning up the old one first: a stale
	// funnel mapping must never outlive the state entry that tracks it.
	if e, err := state.Find(port); err != nil {
		fatal(fmt.Sprintf("state unreadable (%v); refusing to expose", err), 1)
	} else if e != nil {
		if e.OwnerPID != 0 && e.OwnerPID != os.Getpid() && proc.Alive(e.OwnerPID) {
			fail(":%d is already exposed by a running lqr (pid %d) — run `lqr kill %d` first", port, e.OwnerPID, port)
		}
		if err := cleanupEntry(*e); err != nil {
			fail("could not remove previous exposure for :%d: %v — run `lqr kill %d` after checking `tailscale serve status`", port, err, port)
		}
		if _, err := state.Remove(port); err != nil {
			notice.Warnf("stale state not removed: %v", err)
		}
	}

	// explicit flag wins: --lan > --private > --public > auto.
	switch {
	case *lan:
		transport = "lan"
		result.Transport = "lan"
		ip, err := detect.LANIP()
		if err != nil {
			fail("lan ip: %v", err)
		}
		if !detect.IsPrivate(ip) {
			fail("LAN address %s is public; refusing to expose it without auth — use --public with a password and expiry, or --private", ip)
		}
		startProxy(ip)
		url = tunnel.ServeLAN(ip, exposePort)
		for _, msg := range lanWarnings(ip, port, pw != "") {
			notice.Warnf("%s", msg)
		}
	case *private:
		transport = "serve"
		result.Transport = "serve"
		if err := tunnel.EnsureTailscale(); err != nil {
			fail("%v", err)
		}
		if pw != "" {
			startProxy()
		}
		if err := tunnel.FrontConflict(exposePort); err != nil {
			fail("%v", err)
		}
		url, err = tunnel.ServePrivate(exposePort)
		if err != nil {
			fail("expose failed: %v", err)
		}
		setFront()
	case *public:
		if tunnel.EnsureTailscale() == nil && tunnel.Up() {
			transport = "funnel"
			result.Transport = "funnel"
			if pw != "" {
				startProxy()
			}
			for _, msg := range publicWarnings(pw) {
				notice.Warnf("%s", msg)
			}
			if err := tunnel.FrontConflict(exposePort); err != nil {
				fail("%v", err)
			}
			url, err = tunnel.ServePublic(exposePort)
			if err != nil {
				fail("expose failed: %v", err)
			}
			setFront()
		} else if tunnel.CloudflaredAvailable() {
			transport = "cloudflare"
			result.Transport = "cloudflare"
			if pw != "" {
				startProxy()
			}
			for _, msg := range publicWarnings(pw) {
				notice.Warnf("%s", msg)
			}
			qt, err := tunnel.ServeQuick(exposePort)
			if err != nil {
				fail("cloudflare quick tunnel failed: %v (local-only fallback: rerun with --lan)", err)
			}
			url, stopTunnel, tunnelPID, tunnelDone = qt.URL, qt.Stop, qt.PID, qt.Done
		} else {
			fail("--public needs tailscale (funnel) or cloudflared; rerun with --lan for a local-only link")
		}
	default:
		// private by default: tailnet when tailscale is up, LAN otherwise.
		if tunnel.EnsureTailscale() == nil && tunnel.Up() {
			transport = "serve"
			result.Transport = "serve"
			if pw != "" {
				startProxy()
			}
			if err := tunnel.FrontConflict(exposePort); err != nil {
				fail("%v", err)
			}
			url, err = tunnel.ServePrivate(exposePort)
			if err != nil {
				fail("expose failed: %v", err)
			}
			setFront()
		} else {
			transport = "lan"
			result.Transport = "lan"
			notice.Warnf("tailscale unavailable — using LAN link (same wifi only); use --public for an internet link")
			ip, err := detect.LANIP()
			if err != nil {
				fail("lan ip: %v", err)
			}
			if !detect.IsPrivate(ip) {
				fail("LAN address %s is public; refusing to expose it without auth — use --public with a password and expiry, or --private", ip)
			}
			startProxy(ip)
			url = tunnel.ServeLAN(ip, exposePort)
			for _, msg := range lanWarnings(ip, port, pw != "") {
				notice.Warnf("%s", msg)
			}
		}
	}

	result.URL = url

	def := time.Duration(0)
	if transport == "funnel" || transport == "cloudflare" {
		def = 8 * time.Hour
	}
	expiry := def
	if expSet {
		expiry = expOverride
	}
	var expiresAt time.Time
	if expiry > 0 {
		expiresAt = time.Now().Add(expiry)
		result.ExpiresAt = &expiresAt
	}
	protected := pw != ""
	if err := record(port, transport, url, exposePort, protected, expiresAt, tunnelPID, front); err != nil {
		if transport != "lan" {
			if rbErr := offFronts(state.Entry{Port: port, Transport: transport, ProxyPort: exposePort, Front: front}); rbErr != nil {
				fail("state not saved (%v); rollback failed (%v) — check `tailscale serve status`", err, rbErr)
			}
			fail("state not saved (%v); exposure rolled back", err)
		}
		if stopProxy != nil || expiry > 0 {
			fail("state not saved (%v); refusing to run an untracked supervisor", err)
		}
		notice.Warnf("state not saved: %v", err)
	}

	if *jsonOut {
		if protected {
			result.QRURL = display.QRText(url, pw)
			notice.Warnf("qr_url contains the password; do not log this output")
		}
		if err := display.CopyURLSilent(url); err != nil {
			notice.Warnf("clipboard copy failed (%v)", err)
		}
		result.Errors = notice.Warnings()
		display.PrintJSON(result)
		emittedWarnings = len(result.Errors)
	} else {
		if transport == "lan" {
			display.PrintLAN(url, port)
		} else {
			display.PrintResult(url, port, transport)
		}
		display.PrintStatus(protected, expiresAt, transport)
		display.PrintQR(display.QRText(url, pw), *color)
		display.CopyURL(url)
	}

	if expiry > 0 || stopProxy != nil || stopTunnel != nil {
		supervise(port, exposePort, transport, front, stopProxy, stopTunnel, tunnelDone, expiry)
	}
}

// resolvePassword prefers the flag, then LQR_PASSWORD, and reads one line
// from stdin when the flag is `-` so the secret stays out of argv/history.
// An explicitly empty --password means "no password", not "use the env".
func resolvePassword(flagVal string, set bool) (string, error) {
	if set {
		if flagVal != "-" {
			return flagVal, nil
		}
		return readPasswordLine()
	}
	return os.Getenv("LQR_PASSWORD"), nil
}

func readPasswordLine() (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", fmt.Errorf("read password from terminal: %w", err)
		}
		pw := strings.TrimRight(string(b), "\r\n")
		if pw == "" {
			return "", fmt.Errorf("empty password on stdin")
		}
		return pw, nil
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("read password from stdin: %w", err)
	}
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" {
		return "", fmt.Errorf("empty password on stdin")
	}
	return pw, nil
}

// publicWarnings returns humanized warnings for a public exposure.
func publicWarnings(pw string) []string {
	if pw != "" {
		return nil
	}
	return []string{"public link has no password; anyone with the URL can reach it"}
}

// lanWarnings returns humanized warnings for a LAN exposure. The proxy is the
// link; without a password it is open to the same Wi-Fi.
func lanWarnings(ip string, appPort int, protected bool) []string {
	if protected {
		if detect.OpenOn(ip, appPort) {
			return []string{fmt.Sprintf("the app also answers on %s:%d without auth; the password only protects the lqr link", ip, appPort)}
		}
		return nil
	}
	return []string{"LAN proxy has no password; anyone on this Wi-Fi can reach it"}
}

// record persists the exposure and reports failure. Callers treat a failed
// write as fatal for transports whose mapping outlives the process.
func record(appPort int, transport, url string, exposePort int, protected bool, expiresAt time.Time, pid int, front string) error {
	e := state.Entry{Port: appPort, Transport: transport, URL: url, Created: time.Now(), OwnerPID: os.Getpid()}
	if exposePort != appPort {
		e.ProxyPort = exposePort
	}
	if protected {
		e.Protected = true
	}
	if !expiresAt.IsZero() {
		e.ExpiresAt = &expiresAt
	}
	if pid != 0 {
		e.PID = pid
	}
	if front != "" {
		e.Front = front
	}
	return state.Upsert(e)
}

// supervise blocks as the per-run supervisor (SCOPE architecture): the
// password proxy and the cloudflared child are local processes that must
// stay alive, and --expires needs something around to tear down. Ctrl+C,
// SIGTERM/SIGHUP, timer, tunnel death, or kill-from-elsewhere tears down
// tunnel + proxy + state, then exits.
func supervise(appPort, exposePort int, transport, front string, stopProxy, stopTunnel func(), tunnelDone <-chan struct{}, expiry time.Duration) {
	if expiry > 0 {
		fmt.Fprintf(os.Stderr, "  Supervisor: foreground for %s (Ctrl+C tears down early).\n", expiry)
	} else {
		fmt.Fprintln(os.Stderr, "  Supervisor: foreground while tunnel/proxy runs (Ctrl+C tears down).")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), signals()...)
	defer cancel()
	var timer <-chan time.Time
	if expiry > 0 {
		timer = time.After(expiry)
	}
	// if someone runs `lqr kill` in another terminal, our state entry
	// vanishes — exit instead of supervising a dead mapping.
	watch := time.NewTicker(10 * time.Second)
	defer watch.Stop()
	for {
		select {
		case <-ctx.Done():
			teardown(appPort, exposePort, transport, front, stopProxy, stopTunnel, "interrupted — torn down", 0)
		case t := <-timer:
			teardown(appPort, exposePort, transport, front, stopProxy, stopTunnel, "expired at "+t.Format("15:04")+" — torn down", 0)
		case <-tunnelDone:
			teardown(appPort, exposePort, transport, front, stopProxy, stopTunnel, "tunnel process exited — torn down", 1)
		case <-watch.C:
			e, err := state.Find(appPort)
			if err != nil {
				continue // a read error is not proof that the exposure is gone
			}
			if e == nil || (e.OwnerPID != 0 && e.OwnerPID != os.Getpid()) {
				teardown(appPort, exposePort, transport, front, stopProxy, stopTunnel, "killed from elsewhere — exiting", 0)
			}
		}
	}
}

func teardown(appPort, exposePort int, transport, front string, stopProxy, stopTunnel func(), reason string, code int) {
	if stopTunnel != nil {
		stopTunnel()
	}
	if stopProxy != nil {
		stopProxy()
	}
	owned := ownedByUs(appPort)
	if owned {
		if err := offFronts(state.Entry{Port: appPort, Transport: transport, ProxyPort: exposePort, Front: front}); err != nil {
			notice.Warnf("%v; state kept so `lqr ls` still shows it", err)
		} else if _, err := state.RemoveOwned(appPort, os.Getpid()); err != nil {
			notice.Warnf("state not removed: %v", err)
		}
	}
	if transport == "lan" {
		reason = strings.Replace(reason, "torn down", "lqr stopped its proxy (app keeps running)", 1)
	}
	if jsonMode {
		all := notice.Warnings()
		var fresh []string
		if emittedWarnings < len(all) {
			fresh = append(fresh, all[emittedWarnings:]...)
		}
		if code != 0 {
			fresh = append(fresh, reason)
		}
		if len(fresh) > 0 {
			out := result
			out.Errors = fresh
			display.PrintJSON(out)
		}
	}
	fmt.Fprintf(os.Stderr, "\nlqr: %s\n", reason)
	os.Exit(code)
}

// ownedByUs reports whether the current state entry for appPort still belongs
// to this process. If a newer run replaced it, this supervisor must not remove
// the newer front or state entry.
func ownedByUs(appPort int) bool {
	e, err := state.Find(appPort)
	if err != nil {
		notice.Warnf("state unreadable during teardown: %v", err)
		return false
	}
	if e == nil {
		return false
	}
	return e.OwnerPID == 0 || e.OwnerPID == os.Getpid()
}

// cleanupEntry tears down whatever a previous run left behind. It never
// touches ports lqr did not record. A front it cannot remove is an error:
// proceeding would leave an untracked mapping behind.
func cleanupEntry(e state.Entry) error {
	if e.Transport == "cloudflare" && e.PID != 0 && proc.Alive(e.PID) {
		if !proc.Matches(e.PID, "cloudflared") {
			notice.Warnf("stale pid %d is no longer cloudflared — not killing it", e.PID)
		} else if p, err := os.FindProcess(e.PID); err == nil {
			if err := p.Kill(); err != nil {
				notice.Warnf("stale tunnel pid %d not killed: %v", e.PID, err)
			}
		}
	}
	return offFronts(e)
}

// offFronts removes tailscale fronts for an entry. When the recorded front
// is known, it is removed only when exactly one handler is on it and that
// handler still points at the backend lqr recorded. A front with multiple
// handlers is left alone and returns an error if any handler still points at
// our backend, so state is kept. A front that was retaken (nothing points at
// us) is left alone and returns nil, so stale state can be dropped.
func offFronts(e state.Entry) error {
	if e.Transport != "funnel" && e.Transport != "serve" {
		return nil
	}
	if e.Front != "" {
		maps, err := tunnel.Mappings()
		if err != nil {
			return fmt.Errorf("cannot read tailscale serve status: %w", err)
		}
		var fronts []tunnel.Mapping
		for _, m := range maps {
			if m.Front == e.Front {
				fronts = append(fronts, m)
			}
		}
		if len(fronts) == 0 {
			return nil // already gone
		}
		expected := e.Port
		if e.ProxyPort != 0 {
			expected = e.ProxyPort
		}
		if len(fronts) != 1 {
			if !frontHasBackend(fronts, expected) {
				notice.Warnf("front %s no longer serves :%d; leaving it", e.Front, expected)
				return nil
			}
			return fmt.Errorf("front %s has %d handlers and still serves :%d", e.Front, len(fronts), expected)
		}
		if ok, live := frontBackendsMatch(fronts, expected); !ok {
			notice.Warnf("front %s now serves %s, not :%d; leaving it", e.Front, live, expected)
			return nil
		}
		if err := tunnel.OffFront(e.Front); err != nil {
			return fmt.Errorf("front %s not removed: %w", e.Front, err)
		}
		return nil
	}
	target := e.Port
	if e.ProxyPort != 0 {
		target = e.ProxyPort
	}
	fronts, err := tunnel.FrontsForPort(target)
	if err != nil {
		return fmt.Errorf("tailscale status failed: %w", err)
	}
	for _, m := range fronts {
		if err := tunnel.OffFront(m.Front); err != nil {
			return fmt.Errorf("front %s not removed: %w", m.Front, err)
		}
	}
	return nil
}

// frontBackendsMatch reports whether every handler on a front points at wantPort.
func frontBackendsMatch(fronts []tunnel.Mapping, wantPort int) (bool, string) {
	want := strconv.Itoa(wantPort)
	for _, m := range fronts {
		u, err := url.Parse(m.Proxy)
		if err != nil || u.Port() != want {
			return false, m.Proxy
		}
	}
	return true, ""
}

// frontHasBackend reports whether any handler on a front points at wantPort.
func frontHasBackend(fronts []tunnel.Mapping, wantPort int) bool {
	want := strconv.Itoa(wantPort)
	for _, m := range fronts {
		u, err := url.Parse(m.Proxy)
		if err == nil && u.Port() == want {
			return true
		}
	}
	return false
}

func runLs() {
	entries, err := state.Load()
	if err != nil {
		fatalList(fmt.Sprintf("state unreadable: %v", err), 1)
	}
	if len(entries) == 0 {
		if jsonMode {
			display.PrintJSON(display.ListResult{Exposures: []display.ListEntry{}, Errors: notice.Warnings()})
			return
		}
		fmt.Println("no active exposures (lqr never ran, or all killed)")
		return
	}
	var maps []tunnel.Mapping
	mapsKnown := false
	if err := tunnel.EnsureTailscale(); err == nil && tunnel.Up() {
		if m, err := tunnel.Mappings(); err == nil {
			maps, mapsKnown = m, true
		}
	}
	if jsonMode {
		out := display.ListResult{Exposures: make([]display.ListEntry, 0, len(entries))}
		for _, e := range entries {
			out.Exposures = append(out.Exposures, display.ListEntry{
				Port:      e.Port,
				Transport: e.Transport,
				URL:       e.URL,
				Created:   e.Created,
				Protected: e.Protected,
				ExpiresAt: e.ExpiresAt,
				Status:    live(e, maps, mapsKnown),
			})
		}
		out.Errors = notice.Warnings()
		display.PrintJSON(out)
		return
	}
	for _, e := range entries {
		fmt.Printf("  :%-5d %-10s %s  %s  %s\n", e.Port, e.Transport, e.URL, e.Created.Format("15:04 Mon"), live(e, maps, mapsKnown))
	}
	fmt.Println("kill: lqr kill [port|all]")
}

func live(e state.Entry, maps []tunnel.Mapping, mapsKnown bool) string {
	switch e.Transport {
	case "lan":
		p := e.Port
		if e.ProxyPort != 0 {
			if e.OwnerPID != 0 && !proc.Alive(e.OwnerPID) {
				return "stale (process gone)"
			}
			p = e.ProxyPort
		}
		if detect.Open(p) {
			return "live"
		}
		return "stale (port closed)"
	case "cloudflare":
		if e.PID != 0 && (!proc.Alive(e.PID) || !proc.Matches(e.PID, "cloudflared")) {
			return "stale (tunnel process gone)"
		}
		p := e.Port
		if e.ProxyPort != 0 {
			p = e.ProxyPort
		}
		if detect.Open(p) {
			return "live"
		}
		return "stale (proxy closed)"
	}
	if !mapsKnown {
		return "unknown (tailscale unavailable)"
	}
	if e.ProxyPort != 0 && !detect.Open(e.ProxyPort) {
		return "stale (proxy closed)"
	}
	match := e.Port
	if e.ProxyPort != 0 {
		match = e.ProxyPort
	}
	want := strconv.Itoa(match)
	for _, m := range maps {
		u, err := url.Parse(m.Proxy)
		if err == nil && u.Port() == want {
			return "live"
		}
	}
	return "stale (mapping gone)"
}

func runKill(portArg, second string) {
	target := portArg
	if target == "" {
		target = second
	}
	if target == "" {
		fatalKill("usage: lqr kill [port|all]", 1)
	}
	if target == "all" {
		entries, err := state.Load()
		if err != nil {
			fatalKill(fmt.Sprintf("state unreadable: %v", err), 1)
		}
		removed := 0
		var errs []string
		for _, e := range entries {
			ok, _, err := killOne(e.Port)
			if err != nil {
				errs = append(errs, fmt.Sprintf(":%d: %v", e.Port, err))
				continue
			}
			if ok {
				removed++
			}
		}
		if jsonMode {
			display.PrintJSON(display.KillResult{Removed: removed, Errors: append(notice.Warnings(), errs...)})
		} else {
			for _, msg := range errs {
				fmt.Fprintf(os.Stderr, "lqr: %s\n", msg)
			}
			fmt.Printf("killed %d exposure(s)\n", removed)
		}
		if len(errs) > 0 {
			os.Exit(1)
		}
		return
	}
	port, err := strconv.Atoi(target)
	if err != nil || port < 1 || port > 65535 {
		fatalKill(fmt.Sprintf("invalid port %q", target), 1)
	}
	removed, transport, err := killOne(port)
	if jsonMode {
		res := display.KillResult{Port: port, Transport: transport, Removed: boolToInt(removed), Errors: notice.Warnings()}
		if err != nil {
			res.Errors = append(res.Errors, err.Error())
			display.PrintJSON(res)
			os.Exit(1)
		}
		display.PrintJSON(res)
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "lqr: %v\n", err)
		os.Exit(1)
	}
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// killOne only touches ports lqr tracks. Untracked ports are refused:
// never tear down mappings lqr didn't create (e.g., your opencode serve).
func killOne(port int) (removed bool, transport string, err error) {
	e, err := state.Find(port)
	if err != nil {
		return false, "", fmt.Errorf("state unreadable: %v", err)
	}
	if e == nil {
		return false, "", fmt.Errorf(":%d not managed by lqr (no state entry) — refusing. check `tailscale serve status`", port)
	}
	transport = e.Transport
	if e.Transport == "cloudflare" {
		switch {
		case e.PID == 0:
			return false, transport, fmt.Errorf(":%d has no recorded tunnel pid; state kept — kill cloudflared manually", port)
		case !proc.Alive(e.PID):
			if !jsonMode {
				fmt.Fprintf(os.Stderr, "  tunnel pid %d already gone\n", e.PID)
			}
		case !proc.Matches(e.PID, "cloudflared"):
			notice.Warnf("pid %d is no longer cloudflared; treating the tunnel as gone", e.PID)
		default:
			p, ferr := os.FindProcess(e.PID)
			if ferr != nil {
				return false, transport, fmt.Errorf("tunnel pid %d not found: %v; state kept", e.PID, ferr)
			}
			if kerr := p.Kill(); kerr != nil {
				return false, transport, fmt.Errorf("tunnel pid %d not killed: %v; state kept", e.PID, kerr)
			}
			if !jsonMode {
				fmt.Printf("  tunnel pid %d killed\n", e.PID)
			}
		}
	}
	if e.OwnerPID != 0 && e.OwnerPID != os.Getpid() && proc.Alive(e.OwnerPID) {
		if !proc.Matches(e.OwnerPID, selfName()) {
			return false, transport, fmt.Errorf("supervisor pid %d is not %s; not killing it; state kept", e.OwnerPID, selfName())
		}
		p, ferr := os.FindProcess(e.OwnerPID)
		if ferr != nil {
			return false, transport, fmt.Errorf("supervisor pid %d not found: %v; state kept", e.OwnerPID, ferr)
		}
		if kerr := p.Kill(); kerr != nil {
			return false, transport, fmt.Errorf("supervisor pid %d not killed: %v; state kept", e.OwnerPID, kerr)
		}
		if !jsonMode {
			fmt.Printf("  supervisor pid %d killed\n", e.OwnerPID)
		}
	}
	if oerr := offFronts(*e); oerr != nil {
		return false, transport, fmt.Errorf("%v; state kept so `lqr ls` still shows it", oerr)
	}
	removed, rerr := state.Remove(port)
	if rerr != nil {
		return false, transport, fmt.Errorf("state not updated: %v", rerr)
	}
	if removed && !jsonMode {
		fmt.Printf("killed :%d (%s)\n", port, transport)
	}
	return removed, transport, nil
}

func isNumeric(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

func resolvePort(arg string) (int, error) {
	if arg != "" {
		return detect.ParsePort(arg)
	}
	return detect.ScanCommon()
}

// fatal prints the error, records it, and emits the JSON object in --json
// mode before exiting. Every fatal path goes through this.
func fatal(msg string, code int) {
	fmt.Fprintf(os.Stderr, "lqr: %s\n", msg)
	result.Errors = append(notice.Warnings(), msg)
	if jsonMode {
		display.PrintJSON(result)
	}
	os.Exit(code)
}

func fatalList(msg string, code int) {
	fmt.Fprintf(os.Stderr, "lqr: %s\n", msg)
	if jsonMode {
		display.PrintJSON(display.ListResult{Exposures: []display.ListEntry{}, Errors: append(notice.Warnings(), msg)})
	}
	os.Exit(code)
}

func fatalKill(msg string, code int) {
	fmt.Fprintf(os.Stderr, "lqr: %s\n", msg)
	if jsonMode {
		display.PrintJSON(display.KillResult{Errors: append(notice.Warnings(), msg)})
	}
	os.Exit(code)
}

// jsonRequested scans raw args because flag parsing can fail before --json is
// parsed.
func jsonRequested(args []string) bool {
	on := false
	for _, a := range args {
		switch {
		case a == "--json" || a == "-json":
			on = true
		case strings.HasPrefix(a, "--json="):
			if v, err := strconv.ParseBool(strings.TrimPrefix(a, "--json=")); err == nil {
				on = v
			}
		case strings.HasPrefix(a, "-json="):
			if v, err := strconv.ParseBool(strings.TrimPrefix(a, "-json=")); err == nil {
				on = v
			}
		}
	}
	return on
}

// selfName is this executable's basename, used to verify that a recorded
// owner pid still points at lqr before killing it.
func selfName() string {
	if p, err := os.Executable(); err == nil {
		return filepath.Base(p)
	}
	return "lqr"
}
