package mirroring

import (
	"maps"

	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
)

// issueState selects the issues of a project that are closed, or are not.
type issueState struct {
	path   string
	closed bool
}

func (k *entityKeys) titles(path string, closed bool) []string {
	k.mu.RLock()
	defer k.mu.RUnlock()

	return k.issueStates[issueState{path, closed}]
}

func (k *entityKeys) setStates(states map[issueState][]string) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if k.issueStates == nil {
		k.issueStates = make(map[issueState][]string)
	}

	maps.Copy(k.issueStates, states)
}

func (k *entityKeys) get(entityName, path string) ([]string, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()

	byPath := k.issues
	if entityName == telemetry.EntityRelease {
		byPath = k.releases
	}

	keys, ok := byPath[path]

	return keys, ok
}

func (k *entityKeys) set(issues, releases map[string][]string) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if k.issues == nil {
		k.issues, k.releases = make(map[string][]string), make(map[string][]string)
	}

	maps.Copy(k.issues, issues)
	maps.Copy(k.releases, releases)
}
