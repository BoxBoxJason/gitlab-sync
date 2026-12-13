package helpers

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGitCachePrune(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	freshEntry := filepath.Join(root, "gitlab.example.com", "group", "fresh.git")
	expiredEntry := filepath.Join(root, "gitlab.example.com", "group", "expired.git")

	writeCacheEntry(t, freshEntry, time.Now())
	writeCacheEntry(t, expiredEntry, time.Now().Add(-48*time.Hour))

	cache, err := NewGitCache(root, 24*time.Hour)
	if err != nil {
		t.Fatalf("NewGitCache failed: %v", err)
	}

	cache.Prune()

	if _, err = os.Stat(freshEntry); err != nil {
		t.Errorf("the fresh entry was removed: %v", err)
	}

	if _, err = os.Stat(expiredEntry); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the expired entry was kept (stat error: %v)", err)
	}
}

func TestGitCachePruneDisabled(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	entry := filepath.Join(root, "gitlab.example.com", "group", "ancient.git")
	writeCacheEntry(t, entry, time.Now().Add(-10000*time.Hour))

	cache, err := NewGitCache(root, 0)
	if err != nil {
		t.Fatalf("NewGitCache failed: %v", err)
	}

	cache.Prune()

	if _, err = os.Stat(entry); err != nil {
		t.Errorf("an entry was expired although expiry is disabled: %v", err)
	}
}

// writeCacheEntry creates a cache entry whose last sync happened at lastUsed.
func writeCacheEntry(t *testing.T, entryPath string, lastUsed time.Time) {
	t.Helper()

	if err := os.MkdirAll(entryPath, 0o700); err != nil {
		t.Fatalf("failed to create the cache entry %q: %v", entryPath, err)
	}

	markerPath := filepath.Join(entryPath, lastUsedFileName)
	if err := os.WriteFile(markerPath, []byte(lastUsed.UTC().Format(time.RFC3339)+"\n"), 0o600); err != nil {
		t.Fatalf("failed to write the usage marker of %q: %v", entryPath, err)
	}

	if err := os.Chtimes(markerPath, lastUsed, lastUsed); err != nil {
		t.Fatalf("failed to age the usage marker of %q: %v", entryPath, err)
	}
}

func TestPruneOnlyRemovesCacheEntries(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	old := time.Now().Add(-30 * 24 * time.Hour)
	checkout := filepath.Join(root, "my-project", ".git")
	bare := filepath.Join(root, "backup", "project.git")
	interrupted := filepath.Join(root, "gitlab.example.com", "group", "partial.git")

	for _, dir := range []string{checkout, bare, interrupted} {
		err := os.MkdirAll(dir, 0o700)
		if err != nil {
			t.Fatal(err)
		}

		err = os.Chtimes(dir, old, old)
		if err != nil {
			t.Fatal(err)
		}
	}

	// A clone that was killed leaves its lock file behind, and no marker.
	err := os.WriteFile(interrupted+cacheLockSuffix, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	cache, err := NewGitCache(root, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	cache.Prune()

	for _, dir := range []string{checkout, bare} {
		_, err = os.Stat(dir)
		if err != nil {
			t.Errorf("Prune removed a directory the cache never created: %v", err)
		}
	}

	_, err = os.Stat(interrupted)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an expired entry of the cache was kept: %v", err)
	}
}
