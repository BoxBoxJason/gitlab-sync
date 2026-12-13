package helpers

import (
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
)

// TestMirrorRepoKeepStaleRefs checks that with KeepStaleRefs the destination
// keeps both the refs created on it only and the refs the source dropped, while
// the refs the source holds are still pushed.
func TestMirrorRepoKeepStaleRefs(t *testing.T) {
	t.Parallel()

	srcDir := filepath.Join(t.TempDir(), "srcrepo.git")
	seedBareRepo(t, srcDir)

	srcRepo, err := git.PlainOpen(srcDir)
	if err != nil {
		t.Fatal(err)
	}

	head, err := srcRepo.Head()
	if err != nil {
		t.Fatal(err)
	}

	setRef(t, srcRepo, "refs/heads/feature", head.Hash())
	setRef(t, srcRepo, "refs/tags/v1.0.0", head.Hash())

	destDir := filepath.Join(t.TempDir(), "destrepo.git")
	if _, err = git.PlainInit(destDir, true); err != nil {
		t.Fatal(err)
	}

	keep := MirrorPushOptions{KeepStaleRefs: true}

	if err = MirrorRepo(nil, fileScheme+srcDir, fileScheme+destDir, nil, nil, keep, nil); err != nil {
		t.Fatalf("first MirrorRepo failed: %v", err)
	}

	// Refs created on the destination only, and refs the source drops.
	destRepo, err := git.PlainOpen(destDir)
	if err != nil {
		t.Fatal(err)
	}

	setRef(t, destRepo, "refs/heads/local/work", head.Hash())
	setRef(t, destRepo, "refs/tags/local-tag", head.Hash())
	removeRef(t, srcRepo, "refs/heads/feature")
	removeRef(t, srcRepo, "refs/tags/v1.0.0")
	setRef(t, srcRepo, "refs/heads/other", head.Hash())

	if err = MirrorRepo(nil, fileScheme+srcDir, fileScheme+destDir, nil, nil, keep, nil); err != nil {
		t.Fatalf("second MirrorRepo failed: %v", err)
	}

	assertRef(t, destDir, "refs/heads/local/work", true)
	assertRef(t, destDir, "refs/tags/local-tag", true)
	assertRef(t, destDir, "refs/heads/feature", true)
	assertRef(t, destDir, "refs/tags/v1.0.0", true)
	assertRef(t, destDir, "refs/heads/other", true)
}

// TestGitCacheMirrorRepoKeepStaleRefs checks that a cached mirroring leaves the
// destination-only refs alone when asked to, even though its pruning fetch drops
// them from the cache entry.
func TestGitCacheMirrorRepoKeepStaleRefs(t *testing.T) {
	t.Parallel()

	sourceDir := filepath.Join(t.TempDir(), "source.git")
	seedBareRepo(t, sourceDir)

	sourceRepo, err := git.PlainOpen(sourceDir)
	if err != nil {
		t.Fatalf("failed to open the source repository: %v", err)
	}

	head, err := sourceRepo.Head()
	if err != nil {
		t.Fatalf("failed to read the source HEAD: %v", err)
	}

	setRef(t, sourceRepo, "refs/heads/feature", head.Hash())

	destinationDir := filepath.Join(t.TempDir(), "destination.git")
	if _, err = git.PlainInit(destinationDir, true); err != nil {
		t.Fatalf("failed to initialize the destination repository: %v", err)
	}

	cache, err := NewGitCache(t.TempDir(), 0)
	if err != nil {
		t.Fatalf("NewGitCache failed: %v", err)
	}

	sourceURL := fileScheme + sourceDir
	destinationURL := fileScheme + destinationDir
	keep := MirrorPushOptions{KeepStaleRefs: true}

	if err = MirrorRepo(cache, sourceURL, destinationURL, nil, nil, keep, nil); err != nil {
		t.Fatalf("first MirrorRepo failed: %v", err)
	}

	// A new tag makes the second run transfer: without it the destination holds
	// every source ref, and the run has nothing to do.
	removeRef(t, sourceRepo, "refs/heads/feature")
	setRef(t, sourceRepo, "refs/tags/v2", head.Hash())

	if err = MirrorRepo(cache, sourceURL, destinationURL, nil, nil, keep, nil); err != nil {
		t.Fatalf("second MirrorRepo failed: %v", err)
	}

	entryPath, err := cache.repoPath(sourceURL)
	if err != nil {
		t.Fatalf("repoPath failed: %v", err)
	}

	assertRef(t, entryPath, "refs/heads/feature", false)
	assertRef(t, destinationDir, "refs/heads/feature", true)
}
