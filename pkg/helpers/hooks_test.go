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
}

// TestGitHooks runs a cached mirroring twice: the first run misses the cache,
// the second one hits it, and both push once.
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

	for run := range 2 {
		err = MirrorRepo(cache, fileScheme+sourceDir, fileScheme+destinationDir, nil, nil, MirrorPushOptions{}, nil)
		if err != nil {
			t.Fatalf("MirrorRepo run %d failed: %v", run+1, err)
		}
	}

	wantLookups := []CacheResult{CacheMiss, CacheHit}
	if len(recorder.lookups) != len(wantLookups) || recorder.lookups[0] != wantLookups[0] || recorder.lookups[1] != wantLookups[1] {
		t.Errorf("cache lookups = %v, want %v", recorder.lookups, wantLookups)
	}

	// The second push has nothing to send: "already up to date" is a success.
	if len(recorder.pushes) != 2 || recorder.pushes[0] != nil || recorder.pushes[1] != nil {
		t.Errorf("pushes = %v, want two successful pushes", recorder.pushes)
	}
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
