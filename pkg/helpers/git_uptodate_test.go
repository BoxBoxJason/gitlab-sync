package helpers

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
)

const (
	hashA = "1111111111111111111111111111111111111111"
	hashB = "2222222222222222222222222222222222222222"
)

func hashRef(name, hash string) *plumbing.Reference {
	return plumbing.NewHashReference(plumbing.ReferenceName(name), plumbing.NewHash(hash))
}

func headRef(target string) *plumbing.Reference {
	return plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.ReferenceName(target))
}

func TestRefsInSync(t *testing.T) {
	t.Parallel()

	source := []*plumbing.Reference{
		headRef("refs/heads/main"),
		hashRef("refs/heads/main", hashA),
		hashRef("refs/tags/v1", hashA),
		hashRef("refs/merge-requests/1/head", hashB),
		hashRef("refs/stash", hashB),
	}

	tests := []struct {
		name        string
		destination []*plumbing.Reference
		keepStale   bool
		want        bool
	}{
		{
			name:        "every pushable ref held",
			destination: []*plumbing.Reference{headRef("refs/heads/main"), hashRef("refs/heads/main", hashA), hashRef("refs/tags/v1", hashA)},
			want:        true,
		},
		{
			name:        "destination-only refs of GitLab ignored",
			destination: []*plumbing.Reference{hashRef("refs/heads/main", hashA), hashRef("refs/tags/v1", hashA), hashRef("refs/merge-requests/9/head", hashB), hashRef("refs/pipelines/3", hashB)},
			want:        true,
		},
		{
			name:        "branch behind",
			destination: []*plumbing.Reference{hashRef("refs/heads/main", hashB), hashRef("refs/tags/v1", hashA)},
		},
		{
			name:        "tag missing",
			destination: []*plumbing.Reference{hashRef("refs/heads/main", hashA)},
		},
		{
			name:        "empty destination",
			destination: []*plumbing.Reference{},
		},
		{
			name:        "stale branch deleted by the push",
			destination: []*plumbing.Reference{hashRef("refs/heads/main", hashA), hashRef("refs/tags/v1", hashA), hashRef("refs/heads/old", hashB)},
		},
		{
			name:        "stale tag deleted by the push",
			destination: []*plumbing.Reference{hashRef("refs/heads/main", hashA), hashRef("refs/tags/v1", hashA), hashRef("refs/tags/v0", hashB)},
		},
		{
			name:        "stale refs kept",
			destination: []*plumbing.Reference{hashRef("refs/heads/main", hashA), hashRef("refs/tags/v1", hashA), hashRef("refs/heads/old", hashB)},
			keepStale:   true,
			want:        true,
		},
		{
			name: "destination default branch never deleted",
			destination: []*plumbing.Reference{
				headRef("refs/heads/develop"), hashRef("refs/heads/develop", hashB),
				hashRef("refs/heads/main", hashA), hashRef("refs/tags/v1", hashA),
			},
			want: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			pushOptions := MirrorPushOptions{KeepStaleRefs: test.keepStale}
			if got := refsInSync(source, test.destination, pushOptions); got != test.want {
				t.Errorf("refsInSync = %t, want %t", got, test.want)
			}
		})
	}
}

func TestRefsInSyncOfAnEmptySource(t *testing.T) {
	t.Parallel()

	if !refsInSync([]*plumbing.Reference{}, []*plumbing.Reference{}, MirrorPushOptions{}) {
		t.Error("two empty repositories should be in sync")
	}

	if refsInSync([]*plumbing.Reference{}, []*plumbing.Reference{hashRef("refs/heads/old", hashA)}, MirrorPushOptions{}) {
		t.Error("a destination branch the empty source does not hold should be deleted")
	}

	destinationWithDefaultBranch := []*plumbing.Reference{headRef("refs/heads/main"), hashRef("refs/heads/main", hashA)}
	for _, pushOptions := range []MirrorPushOptions{{}, {KeepStaleRefs: true}} {
		if refsInSync([]*plumbing.Reference{}, destinationWithDefaultBranch, pushOptions) {
			t.Errorf("an emptied source should not be in sync with a filled destination (%+v)", pushOptions)
		}
	}
}

func TestFetchRefSpecs(t *testing.T) {
	t.Parallel()

	source := []*plumbing.Reference{
		headRef("refs/heads/main"),
		hashRef("refs/heads/main", hashA),
		hashRef("refs/tags/v1", hashA),
		hashRef("refs/notes/commits", hashA),
		hashRef("refs/merge-requests/1/head", hashB),
		hashRef("refs/keep-around/"+hashB, hashB),
		hashRef("refs/stash", hashB),
	}

	got := fetchRefSpecs(source)

	want := []config.RefSpec{"refs/heads/*:refs/heads/*", "refs/notes/*:refs/notes/*", "refs/tags/*:refs/tags/*"}
	if !slices.Equal(got, want) {
		t.Errorf("fetchRefSpecs = %v, want %v", got, want)
	}

	for _, unlisted := range [][]*plumbing.Reference{nil, {}, {hashRef("refs/merge-requests/1/head", hashB)}} {
		if got = fetchRefSpecs(unlisted); !slices.Equal(got, []config.RefSpec{mirrorFetchRefSpec}) {
			t.Errorf("fetchRefSpecs(%v) = %v, want every ref", unlisted, got)
		}
	}
}

// TestMirrorRepoSkipsUpToDateDestination mirrors a repository twice without a
// cache: the second run finds the destination up to date and clones nothing,
// until the source changes.
func TestMirrorRepoSkipsUpToDateDestination(t *testing.T) { //nolint:paralleltest // reads the process-wide git counters
	sourceDir := filepath.Join(t.TempDir(), "source.git")
	seedBareRepo(t, sourceDir)

	destinationDir := filepath.Join(t.TempDir(), "destination.git")
	if _, err := git.PlainInit(destinationDir, true); err != nil {
		t.Fatalf("failed to initialize the destination repository: %v", err)
	}

	sourceURL, destinationURL := fileScheme+sourceDir, fileScheme+destinationDir

	mirror := func(step string) GitStats {
		t.Helper()

		before := GitStatsSnapshot()
		if err := MirrorRepo(nil, sourceURL, destinationURL, nil, nil, MirrorPushOptions{}, nil); err != nil {
			t.Fatalf("%s: MirrorRepo failed: %v", step, err)
		}

		after := GitStatsSnapshot()

		return GitStats{Clones: after.Clones - before.Clones, Pushes: after.Pushes - before.Pushes, UpToDate: after.UpToDate - before.UpToDate}
	}

	if got := mirror("first copy"); got.Clones != 1 || got.Pushes != 1 || got.UpToDate != 0 {
		t.Errorf("first copy: got %+v, want one clone and one push", got)
	}

	if got := mirror("unchanged"); got.Clones != 0 || got.Pushes != 0 || got.UpToDate != 1 {
		t.Errorf("unchanged: got %+v, want no transfer", got)
	}

	tagSourceHead(t, sourceDir, "refs/tags/v2")

	if got := mirror("new tag"); got.Clones != 1 || got.Pushes != 1 {
		t.Errorf("new tag: got %+v, want one clone and one push", got)
	}

	assertRef(t, destinationDir, "refs/tags/v2", true)

	// A ref GitLab keeps for itself is neither downloaded nor compared.
	sourceRepo, err := git.PlainOpen(sourceDir)
	if err != nil {
		t.Fatalf("failed to open the source repository: %v", err)
	}

	head, err := sourceRepo.Head()
	if err != nil {
		t.Fatalf("failed to read the source HEAD: %v", err)
	}

	setRef(t, sourceRepo, "refs/merge-requests/1/head", head.Hash())

	if got := mirror("hidden ref"); got.Clones != 0 || got.UpToDate != 1 {
		t.Errorf("hidden ref: got %+v, want no transfer", got)
	}
}

// TestGitCacheDropsUnfetchedRefs checks that a cache entry holding a ref GitLab
// keeps for itself (as made by a mirror clone of an earlier version) loses it at
// the next refresh, which only fetches what a push carries.
func TestGitCacheDropsUnfetchedRefs(t *testing.T) {
	t.Parallel()

	sourceDir := filepath.Join(t.TempDir(), "source.git")
	seedBareRepo(t, sourceDir)

	destinationDir := filepath.Join(t.TempDir(), "destination.git")
	if _, err := git.PlainInit(destinationDir, true); err != nil {
		t.Fatalf("failed to initialize the destination repository: %v", err)
	}

	cache, err := NewGitCache(t.TempDir(), 0)
	if err != nil {
		t.Fatalf("NewGitCache failed: %v", err)
	}

	sourceURL, destinationURL := fileScheme+sourceDir, fileScheme+destinationDir

	if err = MirrorRepo(cache, sourceURL, destinationURL, nil, nil, MirrorPushOptions{}, nil); err != nil {
		t.Fatalf("first MirrorRepo failed: %v", err)
	}

	entryPath, err := cache.repoPath(sourceURL)
	if err != nil {
		t.Fatalf("repoPath failed: %v", err)
	}

	entry, err := git.PlainOpen(entryPath)
	if err != nil {
		t.Fatalf("failed to open the cache entry: %v", err)
	}

	head, err := entry.Head()
	if err != nil {
		t.Fatalf("failed to read the cache entry HEAD: %v", err)
	}

	setRef(t, entry, "refs/merge-requests/1/head", head.Hash())
	tagSourceHead(t, sourceDir, "refs/tags/v2")

	if err = MirrorRepo(cache, sourceURL, destinationURL, nil, nil, MirrorPushOptions{}, nil); err != nil {
		t.Fatalf("second MirrorRepo failed: %v", err)
	}

	assertRef(t, entryPath, "refs/merge-requests/1/head", false)
	assertRef(t, entryPath, "refs/tags/v2", true)
	assertRef(t, destinationDir, "refs/tags/v2", true)
}

// TestMirrorRepoOfAnEmptySource checks that an empty source mirrored onto an
// empty destination has nothing to transfer, while an empty source mirrored onto
// a destination holding branches still fails, as the clone of an empty
// repository always did: an emptied source is never taken for an up to date one.
func TestMirrorRepoOfAnEmptySource(t *testing.T) {
	t.Parallel()

	sourceDir := filepath.Join(t.TempDir(), "source.git")
	if _, err := git.PlainInit(sourceDir, true); err != nil {
		t.Fatalf("failed to initialize the source repository: %v", err)
	}

	emptyDir := filepath.Join(t.TempDir(), "empty.git")
	if _, err := git.PlainInit(emptyDir, true); err != nil {
		t.Fatalf("failed to initialize the empty destination repository: %v", err)
	}

	if err := MirrorRepo(nil, fileScheme+sourceDir, fileScheme+emptyDir, nil, nil, MirrorPushOptions{}, nil); err != nil {
		t.Errorf("empty onto empty: MirrorRepo failed: %v", err)
	}

	filledDir := filepath.Join(t.TempDir(), "filled.git")
	seedBareRepo(t, filledDir)

	if err := MirrorRepo(nil, fileScheme+sourceDir, fileScheme+filledDir, nil, nil, MirrorPushOptions{}, nil); err == nil {
		t.Error("empty onto a filled destination: MirrorRepo succeeded, want the clone error")
	}
}
