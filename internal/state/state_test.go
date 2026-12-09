package state

import (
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
