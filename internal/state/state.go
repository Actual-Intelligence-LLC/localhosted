package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type Entry struct {
	Port      int        `json:"port"`
	Transport string     `json:"transport"` // funnel | serve | lan | cloudflare
	URL       string     `json:"url"`
	Created   time.Time  `json:"created"`
	ProxyPort int        `json:"proxyPort,omitempty"`
	Protected bool       `json:"protected,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	PID       int        `json:"pid,omitempty"`      // cloudflared child pid (tunnel dies with it)
	OwnerPID  int        `json:"ownerPid,omitempty"` // lqr process supervising the exposure
	Front     string     `json:"front,omitempty"`    // tailscale https front we created, e.g. "443"
}

// baseDir overrides the state directory in tests. Empty means ~/.lqr.
var baseDir string

func dir() (string, error) {
	if baseDir != "" {
		return baseDir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".lqr"), nil
}

func path() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "exposures.json"), nil
}

func lockPath() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "exposures.lock"), nil
}

// setupLockPath is the cross-process lock that serializes exposure setup.
func setupLockPath() (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "setup.lock"), nil
}

// AcquireSetup blocks until this process owns the setup lock, reporting whether
// it had to wait. Exposure setup is check-then-act across two shared resources
// (the state entry for a port and the tailscale https front), so two runs that
// start together could otherwise both pass the ownership checks and clobber
// each other. Call the returned release before the slow transport call and
// before blocking in the supervisor; process exit releases it anyway.
func AcquireSetup() (release func(), waited bool, err error) {
	p, err := setupLockPath()
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	busy, err := tryLockFile(f)
	if err != nil {
		f.Close()
		return nil, false, err
	}
	if busy {
		waited = true
		if err := lockFile(f); err != nil {
			f.Close()
			return nil, false, err
		}
	}
	// Unlock errors are not actionable: closing the handle drops the lock.
	return func() {
		_ = unlockFile(f)
		f.Close()
	}, waited, nil
}

// withLock serializes read-modify-write operations across processes. Load and
// save are unlocked on purpose: callers that already hold the lock call them
// directly, and locking here would deadlock. Advisory locks die with the
// process, so a crashed run cannot leave the state permanently wedged.
func withLock(fn func() error) (err error) {
	lp, err := lockPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(lp), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(lp, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return err
	}
	defer func() {
		if uerr := unlockFile(f); uerr != nil && err == nil {
			err = uerr
		}
	}()
	return fn()
}

func Load() ([]Entry, error) {
	p, err := path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Entry
	if err := json.Unmarshal(data, &out); err != nil {
		// Never move the file from a read path: a live mapping may exist, and a
		// quarantined file would make the next `lqr kill` claim lqr never
		// managed the port. The caller decides what to do with it.
		return nil, fmt.Errorf("state file corrupt at %s (move it aside, then run `tailscale serve status` and turn off any stale front with `tailscale serve --https=<front> off`): %w", p, err)
	}
	return dedupe(out), nil
}

// dedupe keeps the last entry for each port, matching Upsert's replace rule, so
// a hand-edited or partially written file cannot produce duplicate rows.
func dedupe(entries []Entry) []Entry {
	if len(entries) < 2 {
		return entries
	}
	last := make(map[int]int, len(entries))
	for i, e := range entries {
		last[e.Port] = i
	}
	out := make([]Entry, 0, len(last))
	for i, e := range entries {
		if last[e.Port] == i {
			out = append(out, e)
		}
	}
	return out
}

func save(entries []Entry) error {
	p, err := path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	// write-then-rename: a crash or full disk never leaves a truncated file
	// that would make every future expose untrackable.
	f, err := os.CreateTemp(dir, "exposures-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func Upsert(e Entry) error {
	return withLock(func() error {
		entries, err := Load()
		if err != nil {
			return err
		}
		found := false
		for i, x := range entries {
			if x.Port == e.Port {
				entries[i] = e
				found = true
				break
			}
		}
		if !found {
			entries = append(entries, e)
		}
		return save(entries)
	})
}

// Remove deletes the entry for port, reporting whether one existed.
func Remove(port int) (bool, error) {
	var removed bool
	err := withLock(func() error {
		entries, err := Load()
		if err != nil {
			return err
		}
		kept := make([]Entry, 0, len(entries))
		for _, x := range entries {
			if x.Port == port {
				removed = true
				continue
			}
			kept = append(kept, x)
		}
		if !removed {
			return nil
		}
		return save(kept)
	})
	return removed, err
}

// RemoveOwned deletes the entry for port only when this process owns it.
// A supervisor that lost the port to a newer run must not delete that entry.
func RemoveOwned(port, ownerPID int) (bool, error) {
	var removed bool
	err := withLock(func() error {
		entries, err := Load()
		if err != nil {
			return err
		}
		kept := make([]Entry, 0, len(entries))
		for _, x := range entries {
			if x.Port == port && (x.OwnerPID == 0 || x.OwnerPID == ownerPID) {
				removed = true
				continue
			}
			kept = append(kept, x)
		}
		if !removed {
			return nil
		}
		return save(kept)
	})
	return removed, err
}

func Clear() error {
	return withLock(func() error {
		return save([]Entry{})
	})
}

func Find(port int) (*Entry, error) {
	entries, err := Load()
	if err != nil {
		return nil, err
	}
	for i, x := range entries {
		if x.Port == port {
			return &entries[i], nil
		}
	}
	return nil, nil
}
