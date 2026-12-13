package mirroring

import (
	"fmt"
	"net/http"
	"testing"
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
