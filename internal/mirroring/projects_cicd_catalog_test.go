package mirroring

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// TestCICDCatalogReconciliation covers the CI/CD catalog task of a project
// against a destination whose project is, or is not, in the catalog.
func TestCICDCatalogReconciliation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		mapping *bool
		name    string
		// wantEdits are the bodies of the edits of the project.
		wantEdits []string
		// listed is what the discovery knows, current what getting the project answers.
		listed  bool
		current bool
		graphQL bool
	}{
		{name: "false disables an enabled project", mapping: new(false), current: true, wantEdits: []string{`{"cicd_catalog_enabled":false}`}},
		{name: "unset disables an enabled project", current: true, wantEdits: []string{`{"cicd_catalog_enabled":false}`}},
		{name: "false disables a project GraphQL found enabled", mapping: new(false), listed: true, current: true, graphQL: true, wantEdits: []string{`{"cicd_catalog_enabled":false}`}},
		{name: "false leaves a disabled project alone", mapping: new(false)},
		// Before GitLab 19.3 the project has no cicd_catalog_enabled field to edit.
		{name: "false leaves alone a catalog resource the REST API cannot disable", mapping: new(false), listed: true, graphQL: true},
		{name: "true enables a disabled project", mapping: new(true), wantEdits: []string{`{"cicd_catalog_enabled":true}`}},
		{name: "true leaves an enabled project alone", mapping: new(true), current: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mux, instance := setupEmptyTestServer(t, RoleDestination)
			instance.discovery.withGraphQL = tt.graphQL

			var (
				mutex sync.Mutex
				edits []string
			)

			mux.HandleFunc("/api/v4/projects/42", func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Errorf("failed to read the edit: %v", err)
					}

					mutex.Lock()
					edits = append(edits, strings.TrimSpace(string(body)))
					mutex.Unlock()
				}

				if tt.current {
					writeJSONResponse(w, http.StatusOK, `{"id": 42, "cicd_catalog_enabled": true}`)

					return
				}

				writeJSONResponse(w, http.StatusOK, `{"id": 42}`)
			})

			var (
				waitGroup sync.WaitGroup
				failures  taskFailures
			)

			destination := &gitlab.Project{ID: 42, PathWithNamespace: "group/app", CICDCatalogEnabled: tt.listed}
			enqueueOptionalProjectTasks(instance, instance, &gitlab.Project{}, destination, &mirrorcfg.MirroringOptions{CICDCatalog: tt.mapping}, &waitGroup, &failures)
			waitGroup.Wait()

			if failures.Failed() {
				t.Error("the catalog task failed")
			}

			mutex.Lock()
			defer mutex.Unlock()

			if strings.Join(edits, "\n") != strings.Join(tt.wantEdits, "\n") {
				t.Errorf("edits = %q, want %q", edits, tt.wantEdits)
			}
		})
	}
}

// TestCreateProjectFromSourceCICDCatalog checks that a project is created out of
// the catalog when the mapping keeps it out. One that goes in the catalog is
// added to it once it has its content.
func TestCreateProjectFromSourceCICDCatalog(t *testing.T) {
	t.Parallel()

	tests := []struct {
		want    any
		mapping *bool
		name    string
	}{
		{name: "false", mapping: new(false), want: false},
		{name: "unset", want: false},
		{name: "true", mapping: new(true)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mux, instance := setupEmptyTestServer(t, RoleDestination)
			created := make(chan map[string]any, 1)

			mux.HandleFunc("POST /api/v4/projects", func(w http.ResponseWriter, r *http.Request) {
				args := map[string]any{}

				err := json.NewDecoder(r.Body).Decode(&args)
				if err != nil {
					t.Errorf("failed to read the creation: %v", err)
				}

				created <- args

				writeJSONResponse(w, http.StatusCreated, `{"id": 42}`)
			})

			_, err := instance.CreateProjectFromSource(&gitlab.Project{Name: "app", Path: "app"}, &mirrorcfg.MirroringOptions{DestinationPath: "app", CICDCatalog: tt.mapping})
			if err != nil {
				t.Fatalf("CreateProjectFromSource: %v", err)
			}

			if got := (<-created)["cicd_catalog_enabled"]; got != tt.want {
				t.Errorf("cicd_catalog_enabled = %v, want %v", got, tt.want)
			}
		})
	}
}
