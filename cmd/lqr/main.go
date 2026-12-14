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
	via := flag.String("via", "", "force a transport: tailscale or cloudflare (default: first available)")
	expiresFlag := flag.String("expires", "", "auto-teardown after e.g. 30m, 8h (default 8h on public, none otherwise; 0 disables)")
	password := flag.String("password", "", "protect link with a password (use - to read stdin, or set LQR_PASSWORD)")
	color := flag.Bool("color", false, "randomize QR background color (light, scannable; tty only)")
	jsonOut := flag.Bool("json", false, "print result as one JSON object, suppress human output")
	showVersion := flag.Bool("version", false, "print version and exit")

	// go flag stops at the first positional, so `lqr 3000 --private`
	// would silently ignore the flag. Split subcommands, the port, and
	// positionals from flags, then parse only the flags.
	args := parseArgs(os.Args[1:])
	portArg, subcmd, subArg, positionals, flagArgs := args.portArg, args.subcmd, args.subArg, args.positionals, args.flagArgs
	failParse := func(msg string) {
		// A parse error must be visible without --json, and the JSON shape must
		// match the subcommand even when the bad value came first.
		fmt.Fprintf(os.Stderr, "lqr: %s\n", msg)
		if jsonMode {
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
	if args.err != nil {
		failParse(args.err.Error())
	}
	if err := flag.CommandLine.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		failParse(err.Error())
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

	viaChoice := strings.ToLower(strings.TrimSpace(*via))
	switch viaChoice {
	case "", "auto":
		viaChoice = ""
	case "tailscale", "cloudflare":
	default:
		fatal(fmt.Sprintf("invalid --via %q (use tailscale or cloudflare)", *via), 1)
	}
	if viaChoice == "cloudflare" && (*private || *lan) {
		fatal("--via cloudflare is a public transport; choose --public, or drop --via for a local link", 1)
	}
	if viaChoice == "tailscale" && *lan {
		fatal("--via tailscale cannot be combined with --lan; drop --via", 1)
	}

	// --via cloudflare is only meaningful publicly, so it opts into the public
	// path (and the public port/expiry/warning rules) on its own.
	publicMode := *public || viaChoice == "cloudflare"
	if portArg == "" && publicMode {
		how := "--public"
		if viaChoice == "cloudflare" {
			how = "--via cloudflare"
		}
		fatal(fmt.Sprintf("%s needs an explicit port (lqr 3000 %s); refusing to publish an auto-detected service", how, how), 1)
	}

	passwordSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "password" {
			passwordSet = true
		}
	})

	port, err := resolvePort(portArg)
	if err != nil {
		if portArg == "" {
			fmt.Fprintln(os.Stderr, "usage: lqr [flags] [port] | lqr ls | lqr kill [port|all]  (flags before or after port)")
		}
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
	released, reserved := false, false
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
		if reserved {
			// Drop the reservation and any mapping the failed attempt created,
			// but only when the front still points at our backend.
			if front != "" {
				_ = offFronts(state.Entry{Port: port, Transport: transport, ProxyPort: exposePort, Front: front})
			}
			if _, err := state.RemoveOwned(port, os.Getpid()); err != nil {
				notice.Warnf("reservation not removed: %v", err)
			}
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

	// Setup is check-then-act across two shared resources (the state entry for
	// this port and the tailscale https front), so serialize it: two runs that
	// start together would otherwise both pass the ownership checks and one
	// would silently steal the other's front. The lock is released once the
	// exposure is reserved, before the slow transport call.
	releaseSetup, waited, err := state.AcquireSetup()
	if err != nil {
		fatal(fmt.Sprintf("cannot lock setup (%v); refusing to expose", err), 1)
	}
	if waited {
		fmt.Fprintln(os.Stderr, "lqr: waiting for another lqr start to finish...")
	}
	releaseOnce := func() {
		if !released {
			released = true
			releaseSetup()
		}
	}
	// reserve writes a pending entry so a second start refuses this port while
	// the transport comes up, then releases the setup lock. A serve call can
	// take a CLI timeout; it must not hold the lock. A crash after this point
	// leaves a pending entry that kill, ls, and the next start can recover.
	reserve := func(f string) {
		if rerr := record(port, "pending", "", exposePort, pw != "", time.Time{}, 0, f); rerr != nil {
			fail("could not reserve :%d: %v", port, rerr)
		}
		reserved = true
		releaseOnce()
	}

	// replacing an exposure means cleaning up the old one first: a stale
	// funnel mapping must never outlive the state entry that tracks it.
	if e, err := state.Find(port); err != nil {
		fatal(fmt.Sprintf("state unreadable (%v); refusing to expose", err), 1)
	} else if e != nil {
		if e.OwnerPID != 0 && e.OwnerPID != os.Getpid() && proc.Alive(e.OwnerPID) {
			fail(":%d is already exposed by a running lqr (pid %d) - run `lqr kill %d` first", port, e.OwnerPID, port)
		}
		if err := cleanupEntry(*e); err != nil {
			fail("could not remove previous exposure for :%d: %v - run `lqr kill %d` after checking `tailscale serve status`", port, err, port)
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
			fail("LAN address %s is public; refusing to expose it without auth - use --public with a password and expiry, or --private", ip)
		}
		startProxy(ip)
		reserve("")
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
		f, aerr := allocateFront(false)
		if aerr != nil {
			fail("%v", aerr)
		}
		reserve(f)
		front = f
		url, err = tunnel.ServePrivate(exposePort, f)
		if err != nil {
			fail("expose failed: %v", err)
		}
	case publicMode:
		// one proxy for the whole run: the funnel -> cloudflare fallback
		// must not start a second one.
		if pw != "" {
			startProxy()
		}
		for _, msg := range publicWarnings(pw) {
			notice.Warnf("%s", msg)
		}
		// an explicit --via never probes the transport it excludes.
		tailscaleUp := false
		if viaChoice != "cloudflare" {
			tailscaleUp = tunnel.EnsureTailscale() == nil && tunnel.Up()
		}
		cloudflared := viaChoice != "tailscale" && tunnel.CloudflaredAvailable()
		var funnelErr error
		if tailscaleUp {
			transport = "funnel"
			result.Transport = "funnel"
			var f string
			if f, funnelErr = allocateFront(true); funnelErr == nil {
				reserve(f)
				front = f
				url, funnelErr = tunnel.ServePublic(exposePort, f)
				if funnelErr != nil {
					// Drop the reserved front and any partial mapping, but keep
					// the pending entry so a same-port start still refuses.
					_ = offFronts(state.Entry{Port: port, Transport: "funnel", ProxyPort: exposePort, Front: f})
					front = ""
					_ = record(port, "pending", "", exposePort, pw != "", time.Time{}, 0, "")
				}
			}
		}
		useCloudflare, cerr := choosePublic(viaChoice, tailscaleUp, cloudflared, funnelErr)
		if cerr != nil {
			fail("%v", cerr)
		}
		if useCloudflare {
			if funnelErr != nil {
				notice.Warnf("funnel failed (%v) - falling back to a cloudflare quick tunnel", funnelErr)
			}
			transport = "cloudflare"
			result.Transport = "cloudflare"
			if !reserved {
				reserve("")
			}
			var qt *tunnel.QuickTunnel
			var qerr error
			if viaChoice == "cloudflare" {
				qt, qerr = retryQuickTunnel(exposePort, quickRetryDelays, tunnel.ServeQuick)
			} else {
				qt, qerr = tunnel.ServeQuick(exposePort)
			}
			if qerr != nil {
				fail("%v", qerr)
			}
			url, stopTunnel, tunnelPID, tunnelDone = qt.URL, qt.Stop, qt.PID, qt.Done
		}
	default:
		// private by default: tailnet when tailscale is up, LAN otherwise.
		tailscaleUp := tunnel.EnsureTailscale() == nil && tunnel.Up()
		if viaChoice == "tailscale" && !tailscaleUp {
			fail("tailscale is not installed or not up; --via tailscale does not fall back to LAN. Install/start Tailscale, or rerun with --lan")
		}
		if tailscaleUp {
			transport = "serve"
			result.Transport = "serve"
			if pw != "" {
				startProxy()
			}
			f, aerr := allocateFront(false)
			if aerr != nil {
				fail("%v", aerr)
			}
			reserve(f)
			front = f
			url, err = tunnel.ServePrivate(exposePort, f)
			if err != nil {
				fail("expose failed: %v", err)
			}
		} else {
			transport = "lan"
			result.Transport = "lan"
			notice.Warnf("tailscale unavailable - using LAN link (same wifi only); use --public for an internet link")
			ip, err := detect.LANIP()
			if err != nil {
				fail("lan ip: %v", err)
			}
			if !detect.IsPrivate(ip) {
				fail("LAN address %s is public; refusing to expose it without auth - use --public with a password and expiry, or --private", ip)
			}
			startProxy(ip)
			reserve("")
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
				fail("state not saved (%v); rollback failed (%v) - check `tailscale serve status`", err, rbErr)
			}
			fail("state not saved (%v); exposure rolled back", err)
		}
		if stopProxy != nil || expiry > 0 {
			fail("state not saved (%v); refusing to run an untracked supervisor", err)
		}
		if _, rerr := state.RemoveOwned(port, os.Getpid()); rerr != nil {
			notice.Warnf("reservation not removed: %v", rerr)
		}
		reserved = false
		notice.Warnf("state not saved: %v", err)
	}
	// The exposure is recorded: later starts may proceed. The supervisor must
	// not hold the setup lock for its whole lifetime.
	reserved = false
	releaseOnce()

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

// quickRetryDelays are the waits before each throttled cloudflare retry.
// Explicit --via cloudflare gets these; the automatic fallback fails fast.
var quickRetryDelays = []time.Duration{20 * time.Second, 60 * time.Second}

// retryQuickTunnel retries only the throttle error. Attempts are sequential:
// parallel starts share the same per-network quota, usually fail together, and
// can publish two tunnels when they do not.
func retryQuickTunnel(port int, delays []time.Duration, serve func(int) (*tunnel.QuickTunnel, error)) (*tunnel.QuickTunnel, error) {
	for attempt := 0; ; attempt++ {
		qt, err := serve(port)
		if err == nil {
			return qt, nil
		}
		if !errors.Is(err, tunnel.ErrQuickTunnelThrottled) || attempt >= len(delays) {
			return nil, err
		}
		notice.Warnf("cloudflare is rate-limiting new quick tunnels; retrying in %ds (attempt %d of %d)", int(delays[attempt].Seconds()), attempt+2, len(delays)+1)
		time.Sleep(delays[attempt])
	}
}

// choosePublic decides the public transport after the funnel attempt. via is
// the explicit --via choice ("" for automatic). A forced transport never
// consults the other one, and its error names the flag that would work.
func choosePublic(via string, tailscaleUp, cloudflared bool, funnelErr error) (bool, error) {
	switch via {
	case "tailscale":
		if !tailscaleUp {
			return false, errors.New("tailscale is not installed or not up; --via tailscale does not fall back. Install/start Tailscale, or rerun with --via cloudflare or --lan")
		}
		if funnelErr != nil {
			return false, fmt.Errorf("funnel failed: %v; free a front with `lqr kill <port>` or enable Funnel for this node, then retry, or rerun with --via cloudflare", funnelErr)
		}
		return false, nil
	case "cloudflare":
		if !cloudflared {
			return false, errors.New("--via cloudflare needs cloudflared on PATH (winget install Cloudflare.cloudflared), or rerun with --via tailscale")
		}
		return true, nil
	}
	if !cloudflared {
		if !tailscaleUp {
			return false, errors.New("--public needs tailscale (funnel) or cloudflared; rerun with --lan for a local-only link")
		}
		if funnelErr != nil {
			return false, fmt.Errorf("funnel failed: %v; --public needs tailscale funnel or cloudflared; rerun with --lan for a local-only link", funnelErr)
		}
	}
	if tailscaleUp && funnelErr == nil {
		return false, nil
	}
	return true, nil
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

// allocateFront picks a free tailscale https front for this exposure. Fronts
// held by a live pending reservation count as used, so a second start while the
// first is still opening its tunnel picks a different front instead of queueing.
func allocateFront(funnel bool) (string, error) {
	maps, err := tunnel.Mappings()
	if err != nil {
		return "", fmt.Errorf("cannot read tailscale serve status: %w", err)
	}
	entries, err := state.Load()
	if err != nil {
		return "", fmt.Errorf("cannot read state: %w", err)
	}
	for _, e := range entries {
		// A dead reservation is reclaimable: its front may be free again.
		if e.Transport == "pending" && e.Front != "" && (e.OwnerPID == 0 || proc.Alive(e.OwnerPID)) {
			maps = append(maps, tunnel.Mapping{Front: e.Front})
		}
	}
	return tunnel.AllocateFront(maps, funnel)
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
	// vanishes; if a newer run replaced it, we were superseded. Exit either
	// way instead of supervising a mapping we no longer own.
	watch := time.NewTicker(10 * time.Second)
	defer watch.Stop()
	for {
		select {
		case <-ctx.Done():
			teardown(appPort, exposePort, transport, front, stopProxy, stopTunnel, "interrupted - torn down", 0)
		case t := <-timer:
			teardown(appPort, exposePort, transport, front, stopProxy, stopTunnel, "expired at "+t.Format("15:04")+" - torn down", 0)
		case <-tunnelDone:
			teardown(appPort, exposePort, transport, front, stopProxy, stopTunnel, "tunnel process exited - torn down", 1)
		case <-watch.C:
			e, err := state.Find(appPort)
			if err != nil {
				continue // a read error is not proof that the exposure is gone
			}
			switch {
			case e == nil:
				teardown(appPort, exposePort, transport, front, stopProxy, stopTunnel, "killed from elsewhere - exiting", 0)
			case e.OwnerPID != 0 && e.OwnerPID != os.Getpid():
				teardown(appPort, exposePort, transport, front, stopProxy, stopTunnel, "superseded by a newer lqr run - exiting", 0)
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
	owned := ownedByUs(appPort, front)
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
// the newer front or state entry. A state read error is not proof either way,
// so it fails closed and names the manual cleanup.
func ownedByUs(appPort int, front string) bool {
	e, err := state.Find(appPort)
	if err != nil {
		if front != "" {
			notice.Warnf("state unreadable during teardown (%v); :%d may still be exposed - check `tailscale serve status` and run `tailscale serve --https=%s off`", err, appPort, front)
		} else {
			notice.Warnf("state unreadable during teardown (%v); check `tailscale serve status` before rerunning :%d", err, appPort)
		}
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
			notice.Warnf("stale pid %d is no longer cloudflared - not killing it", e.PID)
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
// us) is left alone and returns nil, so stale state can be dropped. An entry
// with no recorded front is refused: guessing by port could remove a front
// another tool created.
func offFronts(e state.Entry) error {
	if e.Transport == "pending" && e.Front == "" {
		return nil // a LAN/cloudflare reservation owns no tailscale front
	}
	if e.Transport != "funnel" && e.Transport != "serve" && e.Transport != "pending" {
		return nil
	}
	if e.Front == "" {
		// Legacy state (written before fronts were recorded): use the single
		// mapping that still serves this backend. Ambiguity is refused rather
		// than guessed.
		target := e.Port
		if e.ProxyPort != 0 {
			target = e.ProxyPort
		}
		maps, err := tunnel.Mappings()
		if err != nil {
			return fmt.Errorf("cannot read tailscale serve status: %w", err)
		}
		var fronts []tunnel.Mapping
		for _, m := range maps {
			if proxyTargetsPort(m.Proxy, target) {
				fronts = append(fronts, m)
			}
		}
		switch len(fronts) {
		case 0:
			return nil // nothing serves this backend any more
		case 1:
			if err := tunnel.OffFront(fronts[0].Front); err != nil {
				return fmt.Errorf("front %s not removed: %w", fronts[0].Front, err)
			}
			return nil
		default:
			return fmt.Errorf("no recorded front for :%d and %d front mappings serve it; refusing to guess - check `tailscale serve status`", target, len(fronts))
		}
	}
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

// proxyTargetsPort reports whether a tailscale handler points at port.
func proxyTargetsPort(proxy string, port int) bool {
	u, err := url.Parse(proxy)
	return err == nil && u.Port() == strconv.Itoa(port)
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
	case "pending":
		if e.OwnerPID != 0 && !proc.Alive(e.OwnerPID) {
			return "stale (start died)"
		}
		return "starting"
	case "cloudflare":
		if e.PID == 0 {
			return "unknown (no tunnel pid)"
		}
		if !proc.Alive(e.PID) || !proc.Matches(e.PID, "cloudflared") {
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
	case "serve", "funnel":
		// tailscale-backed, checked below
	default:
		return "unknown (bad transport)"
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
		if e.Front != "" && m.Front != e.Front {
			continue // the entry's front is not this mapping's front
		}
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
		return false, "", fmt.Errorf(":%d not managed by lqr (no state entry) - refusing. check `tailscale serve status`", port)
	}
	transport = e.Transport
	if e.Transport == "cloudflare" {
		switch {
		case e.PID == 0:
			return false, transport, fmt.Errorf(":%d has no recorded tunnel pid; state kept - kill cloudflared manually", port)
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

// cliArgs is raw argv split into flags, positionals, subcommand, and port.
type cliArgs struct {
	flagArgs    []string
	positionals []string
	portArg     string
	subcmd      string
	subArg      string
	err         error
}

// parseArgs separates flags from positionals so flags work before or after the
// port. A value flag only takes the next token when that token is not another
// flag: consuming `--json` as the value of `--expires` silently disabled JSON
// output, and consuming `--lan` as a password changed the transport. Go's flag
// package would consume it anyway, so a dash-prefixed next token is rejected
// here rather than handed to Parse.
func parseArgs(raw []string) cliArgs {
	var out cliArgs
	out.flagArgs = make([]string, 0, len(raw))
	valueFlags := map[string]bool{"password": true, "expires": true, "via": true}
	for i := 0; i < len(raw); i++ {
		a := raw[i]
		if a == "--" {
			out.positionals = append(out.positionals, raw[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") {
			switch {
			case out.subcmd == "" && (a == "ls" || a == "kill"):
				out.subcmd = a
			case out.subcmd == "kill" && out.subArg == "" && (a == "all" || isNumeric(a)):
				out.subArg = a
			case out.subcmd == "" && out.portArg == "" && isNumeric(a):
				out.portArg = a
			default:
				out.positionals = append(out.positionals, a)
			}
			continue
		}
		// `lqr kill -1` is a port attempt, not an unknown flag.
		if out.subcmd == "kill" && out.subArg == "" && isNegativeNumber(a) {
			out.subArg = a
			continue
		}
		out.flagArgs = append(out.flagArgs, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue // value is attached
		}
		if valueFlags[name] && i+1 < len(raw) {
			next := raw[i+1]
			// `--password -` reads stdin; any other dash-prefixed token is a flag.
			if next != "-" && strings.HasPrefix(next, "-") {
				if out.err == nil {
					out.err = fmt.Errorf("flag needs an argument: %s (got %s)", a, next)
				}
				continue // keep scanning so kill/ls is still identified
			}
			i++
			out.flagArgs = append(out.flagArgs, next)
		}
	}
	return out
}

func isNumeric(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

func isNegativeNumber(s string) bool {
	if len(s) < 2 || s[0] != '-' {
		return false
	}
	_, err := strconv.Atoi(s[1:])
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
