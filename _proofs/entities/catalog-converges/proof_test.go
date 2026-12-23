//proof:target internal/mirroring

package mirroring

import (
	"fmt"
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// TestProofCatalogConverges syncs a project in and out of the catalog, found through GraphQL or through a listing
// that leaves the field out or not, with every option and with a project that can be read or not. It ends in the state
// asked for, and is not edited when it was known to be in it.
func TestProofCatalogConverges(t *testing.T) {
	t.Parallel()

	for _, actual := range []bool{true, false} {
		for _, option := range []*bool{nil, new(false), new(true)} {
			for _, status := range []int{http.StatusOK, http.StatusForbidden} {
				for _, found := range []struct{ graphQL, told bool }{{true, actual}, {false, false}, {false, actual}} {
					mux, instance := setupEmptyTestServer(t, RoleDestination)
					instance.discovery.withGraphQL = found.graphQL
					edits := catalogEdits(mux, actual, status, http.StatusOK)
					enabled := option != nil && *option
					state := fmt.Sprintf("in the catalog: %t, asked: %t, found: %+v, read status %d", actual, enabled, found, status)

					project := &gitlab.Project{ID: testProject.ID, CICDCatalogEnabled: found.told}

					err := instance.SyncCICDCatalog(project, &mirrorcfg.MirroringOptions{CICDCatalog: option})
					if err != nil {
						t.Fatalf("%s: %v", state, err)
					}

					final := actual
					for _, edit := range edits() {
						final = edit
					}

					if final != enabled {
						t.Errorf("%s: left in the catalog: %t", state, final)
					}

					known := found.graphQL || found.told || status == http.StatusOK
					if known && actual == enabled && len(edits()) > 0 {
						t.Errorf("%s: edited although it was in sync", state)
					}
				}
			}
		}
	}
}
