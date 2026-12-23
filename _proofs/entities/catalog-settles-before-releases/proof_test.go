//proof:target internal/mirroring

package mirroring

import (
	"bytes"
	"io"
	"math/rand/v2"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// TestProofCatalogSettlesBeforeReleases takes a project out of the catalog while its other tasks run, all with random
// delays. Whether the removal succeeds or not, GitLab answered it before it is asked for anything about releases.
func TestProofCatalogSettlesBeforeReleases(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(39, 40))

	for run := range 60 {
		var answered atomic.Bool

		var created, early atomic.Int32

		status := []int{http.StatusOK, http.StatusForbidden}[random.IntN(2)]
		catalogDelay, attributesDelay := time.Duration(random.IntN(4000))*time.Microsecond, time.Duration(random.IntN(4000))*time.Microsecond

		sourceMux, source := setupEmptyTestServer(t, RoleSource)
		serveReleases(sourceMux, testProject, `[{"tag_name": "v1", "name": "v1"}]`)

		mux, destination := setupEmptyTestServer(t, RoleDestination)
		destination.discovery.withGraphQL = true

		mux.HandleFunc("PUT /api/v4/projects/2", func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}

			if !bytes.Contains(body, []byte("cicd_catalog_enabled")) {
				time.Sleep(attributesDelay)
				writeJSONResponse(w, http.StatusOK, testProject2String)

				return
			}

			time.Sleep(catalogDelay)
			answered.Store(true)
			writeJSONResponse(w, status, testProject2String)
		})

		mux.HandleFunc("/api/v4/projects/2/releases", func(w http.ResponseWriter, r *http.Request) {
			if !answered.Load() {
				early.Add(1)
			}

			if r.Method == http.MethodPost {
				created.Add(1)
				writeJSONResponse(w, http.StatusCreated, `{}`)

				return
			}

			writeJSONResponse(w, http.StatusOK, `[]`)
		})

		project := &gitlab.Project{ID: testProject2.ID, PathWithNamespace: testProject2.PathWithNamespace, CICDCatalogEnabled: true}
		destination.UpdateProjectFromSource(source, testProject, project, &mirrorcfg.MirroringOptions{MirrorReleases: new(true)})

		if early.Load() > 0 || created.Load() != 1 {
			t.Fatalf("run %d: %d release requests before the catalog answer, %d releases created", run, early.Load(), created.Load())
		}
	}
}
