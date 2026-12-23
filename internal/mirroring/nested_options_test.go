package mirroring

import (
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// TestStoreDiscoveryUsesTheClosestMappedGroup maps two nested groups: what is
// below the inner one takes the options of the inner one.
func TestStoreDiscoveryUsesTheClosestMappedGroup(t *testing.T) {
	t.Parallel()

	_, instance := setupEmptyTestServer(t, RoleSource)
	found := &discovery{groups: map[string]*gitlab.Group{}, projects: map[string]*gitlab.Project{}}

	for _, path := range []string{"team", "team/sub", "team/sub/deep"} {
		found.addGroup(&gitlab.Group{FullPath: path})
	}

	found.addProject(&gitlab.Project{PathWithNamespace: "team/sub/deep/app"})

	mapping := &mirrorcfg.MirrorMapping{
		Projects: map[string]*mirrorcfg.MirroringOptions{},
		Groups: map[string]*mirrorcfg.MirroringOptions{
			"team":     {DestinationPath: "outer"},
			"team/sub": {DestinationPath: "inner"},
		},
	}
	instance.storeDiscovery(found, map[string]struct{}{}, map[string]struct{}{"team": {}, "team/sub": {}}, mapping)

	options, ok := mapping.GetProject("team/sub/deep/app")
	if !ok || options.DestinationPath != "inner/deep/app" {
		t.Errorf("project options = %+v, want destination inner/deep/app", options)
	}
}
