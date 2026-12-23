//proof:target internal/mirroring

package mirroring

import (
	"maps"
	"slices"
	"testing"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// TestProofPartialListingIsReported has each page of project listings of up to 4 pages fail, and none. The projects of
// the pages before the failure are stored, and the exit code tells whether there was one.
func TestProofPartialListingIsReported(t *testing.T) { //nolint:paralleltest // uses the process-wide tally
	t.Cleanup(helpers.ResetReported)

	for pages := 1; pages <= 4; pages++ {
		for failing := range pages + 1 {
			helpers.ResetReported()

			listing := &pagedListing{pages: slices.Repeat([]int{2}, pages), failing: failing}
			mux, instance := setupEmptyTestServer(t, RoleDestination)
			mux.Handle("GET /api/v4/projects", listing)

			instance.FetchAndProcessProjectsSmallInstance(nil, map[string]struct{}{"g": {}}, &mirrorcfg.MirrorMapping{})

			read, code := pages, helpers.ExitOK
			if failing > 0 {
				read, code = failing-1, helpers.ExitNonBlocking
			}

			if got, want := slices.Sorted(maps.Keys(instance.Projects)), listing.names(read); !slices.Equal(got, want) {
				t.Errorf("page %d of %d failing: %v stored, want %v", failing, pages, got, want)
			}

			if got := helpers.ExitCode(); got != code {
				t.Errorf("page %d of %d failing: exit code %d, want %d", failing, pages, got, code)
			}
		}
	}
}
