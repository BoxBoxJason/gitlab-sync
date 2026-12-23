//proof:target internal/mirroring

package mirroring

import (
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// TestProofCatalogConverges syncs a project in and out of the catalog with every option. It ends in the state asked
// for, and is not edited when it was in it.
func TestProofCatalogConverges(t *testing.T) {
	t.Parallel()

	for _, actual := range []bool{true, false} {
		for _, option := range []*bool{nil, new(false), new(true)} {
			mux, instance := setupEmptyTestServer(t, RoleDestination)
			edits := catalogEdits(mux, http.StatusOK)
			enabled := option != nil && *option

			project := &gitlab.Project{ID: testProject.ID, CICDCatalogEnabled: actual}

			err := instance.SyncCICDCatalog(project, &mirrorcfg.MirroringOptions{CICDCatalog: option})
			if err != nil {
				t.Fatalf("in the catalog: %t, asked: %t: %v", actual, enabled, err)
			}

			final := actual
			for _, edit := range edits() {
				final = edit
			}

			if final != enabled {
				t.Errorf("in the catalog: %t, asked: %t: left in the catalog: %t", actual, enabled, final)
			}

			if actual == enabled && len(edits()) > 0 {
				t.Errorf("in the catalog: %t: edited although it was in sync", actual)
			}
		}
	}
}
