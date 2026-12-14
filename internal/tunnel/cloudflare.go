package tunnel

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Actual-Intelligence-LLC/localhosted/internal/notice"
)

var quickURL = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

// QuickTunnel is a live cloudflared quick tunnel. The URL dies with the
// child process: Stop is the only teardown, there is nothing server-side
// to reset (unlike tailscale serve state, which persists).
type QuickTunnel struct {
	URL  string
	PID  int
	Stop func()
	Done <-chan struct{} // closed when the child exits

	job io.Closer // kill-on-close job holding the child; nil on non-Windows
}

// CloudflaredAvailable reports whether cloudflared can be found on PATH or in
// a known install location.
func CloudflaredAvailable() bool {
	_, ok := lookupBinary("cloudflared", cloudflaredCandidates())
	return ok
}

// findQuickURL extracts the public URL from one cloudflared log line.
func findQuickURL(line string) string {
	return quickURL.FindString(line)
}

func closeJob(job io.Closer) {
	if job != nil {
		job.Close()
	}
}

// ServeQuick opens a cloudflare quick tunnel to 127.0.0.1:port and returns
// the random public URL. URL is random per run by design - warn accordingly.
// The scanner goroutine drains stderr until the process exits, so a chatty
// tunnel never blocks on a full pipe. Exactly one goroutine calls Wait.
func ServeQuick(port int) (*QuickTunnel, error) {
	target := "http://localhost:" + strconv.Itoa(port)
	cmd := command(cloudflaredBinary(), "tunnel", "--url", target)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("cloudflared start: %w", err)
	}

	// Kill-on-job-close: if lqr dies without Stop (console close, Task
	// Manager, crash), Windows takes cloudflared with it. Best-effort; the
	// tunnel still works without it.
	job, jerr := attachJob(cmd.Process.Pid)
	if jerr != nil {
		notice.Warnf("cloudflared may outlive lqr if it exits abnormally: %v", jerr)
	}

	done := make(chan struct{})
	stop := sync.OnceFunc(func() {
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
		closeJob(job) // only after the kill + reap; it would kill the child itself
	})

	found := make(chan string, 1)
	type exit struct {
		err  error
		tail []string
	}
	exited := make(chan exit, 1)
	go func() {
		defer close(done)
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64*1024), 64*1024)
		var tail []string
		for sc.Scan() {
			line := sc.Text()
			tail = append(tail, line)
			if len(tail) > 5 {
				tail = tail[1:]
			}
			if u := findQuickURL(line); u != "" {
				select {
				case found <- u:
				default:
				}
			}
		}
		exited <- exit{err: cmd.Wait(), tail: tail}
	}()

	select {
	case u := <-found:
		return &QuickTunnel{URL: u, PID: cmd.Process.Pid, Stop: stop, Done: done, job: job}, nil
	case ex := <-exited:
		// the URL and the exit can both be ready; prefer the URL so a tunnel
		// that publishes and dies immediately still reports its link.
		select {
		case u := <-found:
			return &QuickTunnel{URL: u, PID: cmd.Process.Pid, Stop: stop, Done: done, job: job}, nil
		default:
		}
		closeJob(job) // child already reaped by cmd.Wait above
		return nil, startError(ex.err, ex.tail)
	case <-time.After(25 * time.Second):
		stop()
		return nil, fmt.Errorf("timed out waiting for trycloudflare URL after 25s (blocked network? try --via tailscale or --lan)")
	}
}

// startError turns cloudflared's last stderr lines into a message a user can
// act on. The account-less-tunnel banner is dropped: it buries the real line.
func startError(err error, tail []string) error {
	kept := make([]string, 0, len(tail))
	for _, line := range tail {
		if strings.Contains(line, "Thank you for trying Cloudflare Tunnel") {
			continue
		}
		kept = append(kept, line)
	}
	msg := strings.Join(kept, " | ")
	// Cloudflare throttles quick-tunnel creation per network; retrying at once
	// repeats the 429, so name the alternatives rather than a timeout we cannot
	// promise (observed windows outlast five minutes).
	if strings.Contains(msg, "429") || strings.Contains(msg, "Tunnelstore request failed") {
		return errors.New("cloudflare is rate-limiting new quick tunnels from this network (429); retry later, or rerun with --via tailscale or --lan")
	}
	if msg != "" {
		return fmt.Errorf("cloudflared exited before publishing URL: %v: %s (try --via tailscale or --lan)", err, msg)
	}
	return fmt.Errorf("cloudflared exited before publishing URL: %v", err)
}
