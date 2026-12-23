package mirroring

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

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
			edits := catalogEdits(mux, http.StatusOK)

			if !tt.missing {
				project := *testProject
				project.CICDCatalogEnabled = tt.actual
				destination.AddProject(&project)
			}

			output, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() {
				closeErr := output.Close()
				if closeErr != nil {
					t.Error(closeErr)
				}
			})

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
