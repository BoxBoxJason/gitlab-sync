package helpers

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestGitCachePruneSkipsLockedEntry makes sure housekeeping never pulls an
// entry out from under a run that is using it.
func TestGitCachePruneSkipsLockedEntry(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	entry := filepath.Join(root, "gitlab.example.com", "group", "busy.git")
	writeCacheEntry(t, entry, time.Now().Add(-48*time.Hour))

	cache, err := NewGitCache(root, 24*time.Hour)
	if err != nil {
		t.Fatalf("NewGitCache failed: %v", err)
	}

	release, acquired := cache.tryLock(entry)
	if !acquired {
		t.Fatal("failed to lock a free cache entry")
	}

	cache.Prune()

	if _, err = os.Stat(entry); err != nil {
		t.Errorf("a locked entry was pruned: %v", err)
	}

	release()

	cache.Prune()

	if _, err = os.Stat(entry); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the entry was not pruned once released (stat error: %v)", err)
	}
}

func TestGitCacheTryLockIsExclusive(t *testing.T) {
	t.Parallel()

	cache, err := NewGitCache(t.TempDir(), 0)
	if err != nil {
		t.Fatalf("NewGitCache failed: %v", err)
	}

	entry := filepath.Join(cache.Root(), "gitlab.example.com", "group", "repo.git")

	release, acquired := cache.tryLock(entry)
	if !acquired {
		t.Fatal("failed to lock a free cache entry")
	}

	if _, taken := cache.tryLock(entry); taken {
		t.Error("the same cache entry was locked twice")
	}

	release()

	secondRelease, acquired := cache.tryLock(entry)
	if !acquired {
		t.Fatal("failed to lock a released cache entry")
	}

	secondRelease()
}

// TestLockLeftByADeadRunIsFree checks that a lock file nobody holds, as a run
// that died leaves behind, is taken at once by exactly one of many runs.
func TestLockLeftByADeadRunIsFree(t *testing.T) {
	t.Parallel()

	const rounds, processes = 50, 8

	path := filepath.Join(t.TempDir(), "repo.git.lock")

	err := os.WriteFile(path, []byte("1234\n"), 0o600)
	if err != nil {
		t.Fatalf("failed to write the lock file: %v", err)
	}

	for round := range rounds {
		var wg sync.WaitGroup

		acquired := make(chan *fileLock, processes)

		for range processes {
			wg.Go(func() {
				lock, lockErr := acquireFileLock(path, 0)
				if lockErr == nil {
					acquired <- lock
				}
			})
		}

		wg.Wait()
		close(acquired)

		if count := len(acquired); count != 1 {
			t.Fatalf("round %d: %d holders of the same lock", round, count)
		}

		for lock := range acquired {
			lock.release()
		}
	}
}
