package mirroring

import (
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

func TestPullMirrorDetails(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleDestination)

	mux.HandleFunc("/api/v4/groups/copy/projects", func(w http.ResponseWriter, r *http.Request) {
		if requireGet(w, r) && r.URL.Query().Get("include_subgroups") == "true" {
			writeJSONResponse(w, http.StatusOK, `[{"id": 1, "path_with_namespace": "copy/one", "mirror": true, "mirror_user_id": 9, "mirror_trigger_builds": true, "import_url": "https://src/team/one.git"}]`)
		}
	})
	mux.HandleFunc("/api/v4/projects/2", func(w http.ResponseWriter, r *http.Request) {
		if requireGet(w, r) {
			writeJSONResponse(w, http.StatusOK, `{"id": 2, "path_with_namespace": "else/two", "mirror": true, "mirror_overwrites_diverged_branches": true}`)
		}
	})

	found := &discovery{
		groups: map[string]*gitlab.Group{"copy": {ID: 5, FullPath: "copy"}},
		projects: map[string]*gitlab.Project{
			"copy/one": {ID: 1, PathWithNamespace: "copy/one"},
			"else/two": {ID: 2, PathWithNamespace: "else/two"},
		},
	}

	if err := instance.addPullMirrorDetails(found, []string{"copy", "missing"}); err != nil {
		t.Fatalf("addPullMirrorDetails: %v", err)
	}

	one, two := found.projects["copy/one"], found.projects["else/two"]
	if !one.Mirror || one.MirrorUserID != 9 || !one.MirrorTriggerBuilds || one.ImportURL != "https://src/team/one.git" {
		t.Errorf("copy/one = %+v, want the settings of the group listing", one)
	}

	if !two.Mirror || !two.MirrorOverwritesDivergedBranches {
		t.Errorf("else/two = %+v, want the settings read one by one", two)
	}
}
