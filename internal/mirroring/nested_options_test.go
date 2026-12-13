package mirroring

import (
	"net/http"
	"sync"
	"testing"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// TestRecursiveFetchUsesTheClosestMappedGroup fetches from the outer of two
// mapped groups: what is below the inner one takes the options of the inner one.
func TestRecursiveFetchUsesTheClosestMappedGroup(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleSource)

	for route, body := range map[string]string{
		"/api/v4/groups/team":        `{"id": 1, "full_path": "team"}`,
		"/api/v4/groups/1/subgroups": `[{"id": 2, "full_path": "team/sub"}]`,
		"/api/v4/groups/2/subgroups": `[{"id": 3, "full_path": "team/sub/deep"}]`,
		"/api/v4/groups/3/subgroups": `[]`,
		"/api/v4/groups/1/projects":  `[]`,
		"/api/v4/groups/2/projects":  `[]`,
		"/api/v4/groups/3/projects":  `[{"id": 4, "path_with_namespace": "team/sub/deep/app"}]`,
	} {
		mux.HandleFunc("GET "+route, func(w http.ResponseWriter, r *http.Request) {
			if requireGet(w, r) {
				writeBody(w, body)
			}
		})
	}

	mapping := &mirrorcfg.MirrorMapping{
		Projects: map[string]*mirrorcfg.MirroringOptions{},
		Groups: map[string]*mirrorcfg.MirroringOptions{
			"team":     {DestinationPath: "outer"},
			"team/sub": {DestinationPath: "inner"},
		},
	}

	var waitGroup sync.WaitGroup

	waitGroup.Add(1)
	instance.FetchAndProcessGroupRecursive("team", "team", mapping, &waitGroup)
	waitGroup.Wait()

	options, ok := mapping.GetProject("team/sub/deep/app")
	if !ok || options.DestinationPath != "inner/deep/app" {
		t.Errorf("project options = %+v, want destination inner/deep/app", options)
	}
}
