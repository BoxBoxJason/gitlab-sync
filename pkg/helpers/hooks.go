package helpers

import (
	"sync/atomic"
	"time"
)

// CacheResult is the result of a git repository cache lookup.
type CacheResult string

const (
	// CacheHit means a cached repository was refreshed with a fetch.
	CacheHit CacheResult = "hit"
	// CacheMiss means nothing was cached yet and the repository was cloned.
	CacheMiss CacheResult = "miss"
	// CacheInvalid means the cached repository was unusable and was cloned again.
	CacheInvalid CacheResult = "invalid"
)

// Hooks lets a caller observe what the helpers do (errors reported, git pushes,
// cache lookups), for instance to export metrics, without this package depending
// on how they are recorded. Every field is optional. The functions are called
// synchronously from concurrent goroutines: they must be safe for concurrent use
// and return quickly.
type Hooks struct {
	// OnReport is called for every non-nil error passed to Report, with its severity.
	OnReport func(Severity)
	// OnGitPush is called after every push to a destination repository, with how
	// long it took and its error (nil on success, including "already up to date").
	OnGitPush func(time.Duration, error)
	// OnCacheLookup is called once per repository synced through the git cache.
	OnCacheLookup func(CacheResult)
	// OnRepoUpToDate is called for every mirroring that transferred nothing
	// because the destination already held every source ref.
	OnRepoUpToDate func()
}

//nolint:gochecknoglobals // process-wide observer, set once at startup
var hooks atomic.Pointer[Hooks]

// SetHooks installs h as the observer of the helpers, replacing any previous one.
// It is meant to be called once, before the mirroring starts.
func SetHooks(h Hooks) {
	hooks.Store(&h)
}

// currentHooks returns the installed hooks, or empty ones.
func currentHooks() Hooks {
	if h := hooks.Load(); h != nil {
		return *h
	}

	return Hooks{}
}

func notifyReport(severity Severity) {
	if hook := currentHooks().OnReport; hook != nil {
		hook(severity)
	}
}

func notifyGitPush(duration time.Duration, err error) {
	if hook := currentHooks().OnGitPush; hook != nil {
		hook(duration, err)
	}
}

func notifyCacheLookup(result CacheResult) {
	if hook := currentHooks().OnCacheLookup; hook != nil {
		hook(result)
	}
}

func notifyRepoUpToDate() {
	if hook := currentHooks().OnRepoUpToDate; hook != nil {
		hook()
	}
}
