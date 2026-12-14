package state

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func useTempDir(t *testing.T) {
	t.Helper()
	old := baseDir
	baseDir = t.TempDir()
	t.Cleanup(func() { baseDir = old })
}

// TestWithLockExcludes verifies the advisory lock actually serializes callers.
// Both flock and LockFileEx conflict between separate handles in one process,
// so this exercises the real mechanism rather than a mutex.
func TestWithLockExcludes(t *testing.T) {
	useTempDir(t)

	var inSection atomic.Int32
	var overlapped atomic.Bool
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := withLock(func() error {
				if inSection.Add(1) != 1 {
					overlapped.Store(true)
				}
				time.Sleep(5 * time.Millisecond)
				inSection.Add(-1)
				return nil
			})
			if err != nil {
				t.Errorf("withLock: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if overlapped.Load() {
		t.Fatal("two holders entered the locked section at once")
	}
}

// TestAcquireSetupExcludes checks the cross-process setup lock serializes
// callers, the same way two lqr starts serialize before touching a front.
func TestAcquireSetupExcludes(t *testing.T) {
	useTempDir(t)

	var inSection atomic.Int32
	var overlapped atomic.Bool
	var sawWait atomic.Bool
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			release, waited, err := AcquireSetup()
			if err != nil {
				t.Errorf("AcquireSetup: %v", err)
				return
			}
			if waited {
				sawWait.Store(true)
			}
			if inSection.Add(1) != 1 {
				overlapped.Store(true)
			}
			time.Sleep(5 * time.Millisecond)
			inSection.Add(-1)
			release()
		}()
	}
	close(start)
	wg.Wait()
	if overlapped.Load() {
		t.Fatal("two holders entered the setup section at once")
	}
	if !sawWait.Load() {
		t.Fatal("no caller reported waiting for the held setup lock")
	}
}

// TestLoadCorruptDoesNotMove pins the read path as non-destructive: a corrupt
// file must survive so a later kill can still reason about it.
func TestLoadCorruptDoesNotMove(t *testing.T) {
	useTempDir(t)
	p, err := path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("corrupt state loaded without error")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("Load moved the state file: %v", err)
	}
	if _, err := os.Stat(p + ".corrupt"); err == nil {
		t.Fatal("Load created a .corrupt file")
	}
}

func TestLoadDedupesByPort(t *testing.T) {
	useTempDir(t)
	p, err := path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	data := `[{"port":3000,"transport":"serve","url":"first"},{"port":3000,"transport":"serve","url":"second"}]`
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].URL != "second" {
		t.Fatalf("dedupe kept %+v, want the last entry only", entries)
	}
}

// TestUpsertConcurrent checks that concurrent read-modify-write runs do not
// lose entries.
func TestUpsertConcurrent(t *testing.T) {
	useTempDir(t)

	const n = 64
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- Upsert(Entry{Port: 3000 + i, Transport: "serve", URL: "http://localhost"})
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Upsert: %v", err)
		}
	}

	entries, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(entries) != n {
		t.Fatalf("got %d entries, want %d", len(entries), n)
	}
	seen := make(map[int]bool, n)
	for _, e := range entries {
		seen[e.Port] = true
	}
	for i := 0; i < n; i++ {
		if !seen[3000+i] {
			t.Fatalf("missing entry for port %d", 3000+i)
		}
	}
}
