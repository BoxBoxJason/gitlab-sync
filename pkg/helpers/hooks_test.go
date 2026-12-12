package helpers

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
)

// hookRecorder records the events the helpers hooks receive.
type hookRecorder struct {
	severities []Severity
	pushes     []error
	lookups    []CacheResult
	upToDate   int
	mu         sync.Mutex
}

func (r *hookRecorder) install(t *testing.T) {
	t.Helper()

	SetHooks(Hooks{
		OnReport: func(severity Severity) {
			r.mu.Lock()
			defer r.mu.Unlock()

			r.severities = append(r.severities, severity)
		},
		OnGitPush: func(duration time.Duration, err error) {
			_ = duration

			r.mu.Lock()
			defer r.mu.Unlock()

			r.pushes = append(r.pushes, err)
		},
		OnCacheLookup: func(result CacheResult) {
			r.mu.Lock()
			defer r.mu.Unlock()

			r.lookups = append(r.lookups, result)
		},
		OnRepoUpToDate: func() {
			r.mu.Lock()
			defer r.mu.Unlock()

			r.upToDate++
		},
	})
	t.Cleanup(func() { SetHooks(Hooks{}) })
}

func TestReportHook(t *testing.T) { //nolint:paralleltest // installs the process-wide hooks and reads the error tally
	t.Cleanup(ResetReported)

	var recorder hookRecorder

	recorder.install(t)

	Report(nil)
	ReportBlocking(errors.New("blocking"))
	ReportNonBlocking(errors.New("non-blocking"))

	want := []Severity{SeverityBlocking, SeverityNonBlocking}
	if len(recorder.severities) != len(want) || recorder.severities[0] != want[0] || recorder.severities[1] != want[1] {
		t.Errorf("reported severities = %v, want %v", recorder.severities, want)
	}
}

func TestHooksAreOptional(t *testing.T) { //nolint:paralleltest // installs the process-wide hooks and reads the error tally
	t.Cleanup(ResetReported)
	SetHooks(Hooks{})

	// Must not panic without any hook installed.
	Report(errors.New("no hook"))
	notifyGitPush(time.Second, nil)
	notifyCacheLookup(CacheHit)
	notifyRepoUpToDate()
}

// TestGitHooks runs a cached mirroring three times: the first run misses the
// cache, the second one (after a new tag on the source) hits it, and both push
// once; the third one finds the destination up to date and transfers nothing.
func TestGitHooks(t *testing.T) { //nolint:paralleltest // installs the process-wide hooks
	var recorder hookRecorder

	recorder.install(t)

	sourceDir := filepath.Join(t.TempDir(), "source.git")
	seedBareRepo(t, sourceDir)

	destinationDir := filepath.Join(t.TempDir(), "destination.git")

	_, err := git.PlainInit(destinationDir, true)
	if err != nil {
		t.Fatalf("failed to initialize the destination repository: %v", err)
	}

	cache, err := NewGitCache(t.TempDir(), 0)
	if err != nil {
		t.Fatalf("NewGitCache failed: %v", err)
	}

	mirror := func(run int) {
		err = MirrorRepo(cache, fileScheme+sourceDir, fileScheme+destinationDir, nil, nil, MirrorPushOptions{}, nil)
		if err != nil {
			t.Fatalf("MirrorRepo run %d failed: %v", run, err)
		}
	}

	mirror(1)
	tagSourceHead(t, sourceDir, "refs/tags/v2")
	mirror(2)
	mirror(3)

	wantLookups := []CacheResult{CacheMiss, CacheHit}
	if len(recorder.lookups) != len(wantLookups) || recorder.lookups[0] != wantLookups[0] || recorder.lookups[1] != wantLookups[1] {
		t.Errorf("cache lookups = %v, want %v", recorder.lookups, wantLookups)
	}

	if len(recorder.pushes) != 2 || recorder.pushes[0] != nil || recorder.pushes[1] != nil {
		t.Errorf("pushes = %v, want two successful pushes", recorder.pushes)
	}

	if recorder.upToDate != 1 {
		t.Errorf("up to date mirrorings = %d, want 1", recorder.upToDate)
	}
}

// tagSourceHead points a new ref of the repository at sourceDir at its HEAD commit.
func tagSourceHead(t *testing.T, sourceDir, name string) {
	t.Helper()

	sourceRepo, err := git.PlainOpen(sourceDir)
	if err != nil {
		t.Fatalf("failed to open the source repository: %v", err)
	}

	head, err := sourceRepo.Head()
	if err != nil {
		t.Fatalf("failed to read the source HEAD: %v", err)
	}

	setRef(t, sourceRepo, name, head.Hash())
}

func TestCacheMissOrInvalid(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	if got := cacheMissOrInvalid(filepath.Join(root, "absent.git")); got != CacheMiss {
		t.Errorf("cacheMissOrInvalid(absent) = %q, want %q", got, CacheMiss)
	}

	if got := cacheMissOrInvalid(root); got != CacheInvalid {
		t.Errorf("cacheMissOrInvalid(existing directory) = %q, want %q", got, CacheInvalid)
	}
}
