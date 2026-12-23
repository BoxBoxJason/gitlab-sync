package mirroring

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// catalogEdits serves testProject on mux, answering getStatus when it is read, in the
// CI/CD catalog when inCatalog is set, and editStatus when it is edited. It returns a function listing the catalog states it was asked to take.
func catalogEdits(mux *http.ServeMux, inCatalog bool, getStatus, editStatus int) func() []bool {
	var (
		edits   []bool
		editsMu sync.Mutex
	)

	mux.HandleFunc(fmt.Sprintf("/api/v4/projects/%d", testProject.ID), func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeJSONResponse(w, getStatus, fmt.Sprintf(`{"id": %d, "cicd_catalog_enabled": %t}`, testProject.ID, inCatalog))

			return
		}

		var body struct {
			CICDCatalogEnabled *bool `json:"cicd_catalog_enabled"`
		}

		err := json.NewDecoder(r.Body).Decode(&body)
		if err == nil && body.CICDCatalogEnabled != nil {
			editsMu.Lock()
			defer editsMu.Unlock()

			edits = append(edits, *body.CICDCatalogEnabled)
		}

		writeJSONResponse(w, editStatus, testProjectString)
	})

	return func() []bool {
		editsMu.Lock()
		defer editsMu.Unlock()

		return slices.Clone(edits)
	}
}

func TestSyncCICDCatalog(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		edits []bool
		// getStatus is the answer to getting the project, 200 when unset.
		getStatus int
		// found is the state the project was found with, actual the one getting it tells.
		found, actual, withGraphQL, enabled bool
	}{
		{name: "enable, listed", enabled: true, edits: []bool{true}},
		{name: "enable, already in the catalog", actual: true, enabled: true},
		{name: "enable, discovered out of the catalog", withGraphQL: true, enabled: true, edits: []bool{true}},
		{name: "enable, discovered in the catalog", withGraphQL: true, found: true, actual: true, enabled: true},
		{name: "enable, unreadable", getStatus: http.StatusForbidden, enabled: true, edits: []bool{true}},
		{name: "disable, listed", actual: true, edits: []bool{false}},
		{name: "disable, already out of the catalog"},
		{name: "disable, discovered in the catalog", withGraphQL: true, found: true, actual: true, edits: []bool{false}},
		{name: "disable, discovered out of the catalog", withGraphQL: true},
		{name: "disable, unreadable", getStatus: http.StatusForbidden, edits: []bool{false}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mux, instance := setupEmptyTestServer(t, RoleDestination)
			instance.discovery.withGraphQL = tt.withGraphQL
			edits := catalogEdits(mux, tt.actual, cmp.Or(tt.getStatus, http.StatusOK), http.StatusOK)

			err := instance.SyncCICDCatalog(&gitlab.Project{ID: testProject.ID, CICDCatalogEnabled: tt.found}, &mirrorcfg.MirroringOptions{CICDCatalog: &tt.enabled})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got := edits(); !slices.Equal(got, tt.edits) {
				t.Errorf("catalog edits = %v, want %v", got, tt.edits)
			}
		})
	}
}

func TestSyncCICDCatalogReportsRefusal(t *testing.T) {
	t.Parallel()

	for enabled, want := range map[bool]string{true: "failed to add project", false: "failed to remove project"} {
		mux, instance := setupEmptyTestServer(t, RoleDestination)
		catalogEdits(mux, !enabled, http.StatusOK, http.StatusBadRequest)

		err := instance.SyncCICDCatalog(&gitlab.Project{ID: testProject.ID}, &mirrorcfg.MirroringOptions{CICDCatalog: &enabled})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("SyncCICDCatalog(%t) error = %v, want %q", enabled, err, want)
		}
	}
}

// TestSyncCICDCatalogWithoutOwnerRole checks that a removal refused for lack of permission only fails when ci_cd_catalog is set.
func TestSyncCICDCatalogWithoutOwnerRole(t *testing.T) {
	t.Parallel()

	const refusal = `{"data": {"catalogResourcesDestroy": null}, "errors": [{"message": "The resource that you are attempting to access does not exist or you don't have permission to perform this action"}]}`

	tests := []struct {
		options    *mirrorcfg.MirroringOptions
		name       string
		editStatus int
		wantErr    bool
	}{
		{name: "no options", editStatus: http.StatusForbidden},
		{name: "unset", options: &mirrorcfg.MirroringOptions{}, editStatus: http.StatusForbidden},
		{name: "false", options: &mirrorcfg.MirroringOptions{CICDCatalog: new(false)}, editStatus: http.StatusForbidden, wantErr: true},
		{name: "true", options: &mirrorcfg.MirroringOptions{CICDCatalog: new(true)}, editStatus: http.StatusForbidden, wantErr: true},
		{name: "unset, other refusal", options: &mirrorcfg.MirroringOptions{}, editStatus: http.StatusUnprocessableEntity, wantErr: true},
		{name: "unset, older instance", options: &mirrorcfg.MirroringOptions{}, editStatus: http.StatusBadRequest},
		{name: "false, older instance", options: &mirrorcfg.MirroringOptions{CICDCatalog: new(false)}, editStatus: http.StatusBadRequest, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mux, instance := setupEmptyTestServer(t, RoleDestination)
			instance.discovery.withGraphQL = true
			edits := catalogEdits(mux, true, http.StatusOK, tt.editStatus)

			mux.HandleFunc("/api/graphql", func(w http.ResponseWriter, _ *http.Request) {
				writeJSONResponse(w, http.StatusOK, refusal)
			})

			project := *testProject
			project.CICDCatalogEnabled = !tt.options.InCICDCatalog()

			err := instance.SyncCICDCatalog(&project, tt.options)
			if (err != nil) != tt.wantErr {
				t.Errorf("SyncCICDCatalog() error = %v, want an error: %t", err, tt.wantErr)
			}

			if len(edits()) == 0 {
				t.Error("no catalog edit was sent")
			}
		})
	}
}

// TestSyncCICDCatalogRemovesOnOlderInstance checks the removal on an instance that rejects the project API field.
func TestSyncCICDCatalogRemovesOnOlderInstance(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, answer string
		wantErr      bool
	}{
		{name: "removed", answer: `{"data": {"catalogResourcesDestroy": {"errors": []}}}`},
		{name: "refused", answer: `{"data": {"catalogResourcesDestroy": {"errors": ["refused"]}}}`, wantErr: true},
		{name: "not allowed", answer: `{"data": {"catalogResourcesDestroy": null}, "errors": [{"message": "no permission"}]}`, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mux, instance := setupEmptyTestServer(t, RoleDestination)
			instance.discovery.withGraphQL = true
			catalogEdits(mux, true, http.StatusOK, http.StatusBadRequest)

			var body struct {
				Variables map[string]string `json:"variables"`
			}

			mux.HandleFunc("/api/graphql", func(w http.ResponseWriter, r *http.Request) {
				err := json.NewDecoder(r.Body).Decode(&body)
				if err != nil {
					t.Errorf("failed to decode the GraphQL request: %v", err)
				}

				writeJSONResponse(w, http.StatusOK, tt.answer)
			})

			project := *testProject
			project.CICDCatalogEnabled = true

			err := instance.SyncCICDCatalog(&project, &mirrorcfg.MirroringOptions{})
			if (err != nil) != tt.wantErr {
				t.Errorf("SyncCICDCatalog() error = %v, want an error: %t", err, tt.wantErr)
			}

			if got := body.Variables["projectPath"]; got != testProject.PathWithNamespace {
				t.Errorf("removed project = %q, want %q", got, testProject.PathWithNamespace)
			}
		})
	}
}

// TestUpdateProjectReconcilesCICDCatalog checks that the option reaches the destination, an unset one counting as false.
func TestUpdateProjectReconcilesCICDCatalog(t *testing.T) { //nolint:paralleltest // reports to the process-wide error tally
	helpers.ResetReported()
	t.Cleanup(helpers.ResetReported)

	tests := []struct {
		option *bool
		name   string
		want   bool
	}{
		{name: "unset", option: nil, want: false},
		{name: "false", option: new(false), want: false},
		{name: "true", option: new(true), want: true},
	}

	for _, tt := range tests { //nolint:paralleltest // see above
		t.Run(tt.name, func(t *testing.T) {
			_, source := setupEmptyTestServer(t, RoleSource)
			mux, destination := setupEmptyTestServer(t, RoleDestination)
			edits := catalogEdits(mux, !tt.want, http.StatusOK, http.StatusOK)

			project := *testProject
			project.CICDCatalogEnabled = !tt.want
			destination.UpdateProjectFromSource(source, testProject, &project, &mirrorcfg.MirroringOptions{CICDCatalog: tt.option})

			if got := edits(); !slices.Equal(got, []bool{tt.want}) {
				t.Errorf("catalog edits = %v, want [%t]", got, tt.want)
			}
		})
	}
}

// TestCreateProjectFromSourceLeavesCICDCatalogOut checks that the creation request never holds the catalog state,
// which GitLab refuses from a user who is not an Owner of the namespace, even when it is false.
func TestCreateProjectFromSourceLeavesCICDCatalogOut(t *testing.T) {
	t.Parallel()

	for _, option := range []*bool{nil, new(false), new(true)} {
		mux, instance := setupEmptyTestServer(t, RoleDestination)
		instance.AddGroup(testGroup)

		var body map[string]any

		mux.HandleFunc("/api/v4/projects", func(w http.ResponseWriter, r *http.Request) {
			err := json.NewDecoder(r.Body).Decode(&body)
			if err != nil {
				t.Errorf("failed to decode the creation request: %v", err)
			}

			writeJSONResponse(w, http.StatusCreated, testProjectString)
		})

		_, err := instance.CreateProjectFromSource(testProject, &mirrorcfg.MirroringOptions{DestinationPath: testProject.PathWithNamespace, CICDCatalog: option})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if state, sent := body["cicd_catalog_enabled"]; sent {
			t.Errorf("the creation request holds cicd_catalog_enabled = %v", state)
		}
	}
}

// TestDryRunListsCICDCatalogRemovals checks that a dry run lists the removals from the catalog, and edits nothing.
func TestDryRunListsCICDCatalogRemovals(t *testing.T) { //nolint:paralleltest // replaces the process-wide stdout
	tests := []struct {
		name                             string
		actual, enabled, missing, listed bool
	}{
		{name: "removed", actual: true, listed: true},
		{name: "kept", actual: true, enabled: true},
		{name: "out of the catalog"},
		{name: "not created yet", actual: true, missing: true},
	}

	for _, tt := range tests { //nolint:paralleltest // see above
		t.Run(tt.name, func(t *testing.T) {
			_, source := setupEmptyTestServer(t, RoleSource)
			source.AddProject(testProject)

			mux, destination := setupEmptyTestServer(t, RoleDestination)
			edits := catalogEdits(mux, tt.actual, http.StatusOK, http.StatusOK)

			if !tt.missing {
				destination.AddProject(testProject)
			}

			output, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()

			stdout := os.Stdout
			os.Stdout = output

			defer func() { os.Stdout = stdout }()

			destination.DryRun(source, &mirrorcfg.MirrorMapping{Projects: map[string]*mirrorcfg.MirroringOptions{
				testProject.PathWithNamespace: {DestinationPath: testProject.PathWithNamespace, CICDCatalog: &tt.enabled},
			}})

			printed, err := os.ReadFile(output.Name())
			if err != nil {
				t.Fatal(err)
			}

			if got := strings.Contains(string(printed), "will be removed from the CI/CD catalog"); got != tt.listed {
				t.Errorf("removal listed = %t, want %t in:\n%s", got, tt.listed, printed)
			}

			if got := edits(); len(got) > 0 {
				t.Errorf("the dry run edited the catalog state: %v", got)
			}
		})
	}
}
