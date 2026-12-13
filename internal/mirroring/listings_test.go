package mirroring

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// TestListingsReadEveryPage serves two pages without X-Total-Pages, as GitLab
// does above 10,000 results.
func TestListingsReadEveryPage(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleSource)
	mux.HandleFunc("GET /api/v4/projects", func(w http.ResponseWriter, r *http.Request) {
		if !requireGet(w, r) {
			return
		}

		page := "2"
		if r.URL.Query().Get("page") == "1" {
			page = "1"

			w.Header().Set("X-Next-Page", "2")
		}

		writeBody(w, fmt.Sprintf(`[{"id": %s}]`, page))
	})

	projects, err := instance.FetchAllProjectsSmallInstance()
	if err != nil {
		t.Fatal(err)
	}

	if len(projects) != 2 {
		t.Errorf("listed %d project(s) out of 2", len(projects))
	}
}

func TestPartialProjectListingIsReported(t *testing.T) { //nolint:paralleltest // asserts on the process-wide error tally (helpers.ExitCode)
	helpers.ResetReported()
	t.Cleanup(helpers.ResetReported)

	mux, instance := setupEmptyTestServer(t, RoleSource)
	mux.HandleFunc("GET /api/v4/projects", func(w http.ResponseWriter, r *http.Request) {
		if !requireGet(w, r) {
			return
		}

		if r.URL.Query().Get("page") != "1" {
			w.WriteHeader(http.StatusForbidden)

			return
		}

		w.Header().Set("X-Next-Page", "2")
		writeBody(w, `[{"id": 1, "path_with_namespace": "a/b"}]`)
	})

	mapping := &mirrorcfg.MirrorMapping{
		Projects: map[string]*mirrorcfg.MirroringOptions{},
		Groups:   map[string]*mirrorcfg.MirroringOptions{},
	}
	instance.FetchAndProcessProjectsSmallInstance(map[string]struct{}{"a/b": {}}, nil, mapping)

	if helpers.ExitCode() == helpers.ExitOK {
		t.Error("a truncated project listing leaves the exit code at 0")
	}

	if instance.GetProject("a/b") == nil {
		t.Error("the listed project is not processed")
	}
}
