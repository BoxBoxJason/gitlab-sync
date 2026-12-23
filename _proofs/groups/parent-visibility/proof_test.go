//proof:target internal/mirroring

package mirroring

import (
	"fmt"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestProofParentVisibility ensures 3 nested groups, of which the first ones exist with every combination of
// visibilities, known to the run or only to the instance. Each created group has the visibility of the closest one
// that existed, or the fallback when none did.
func TestProofParentVisibility(t *testing.T) {
	t.Parallel()

	const depth = 3

	mux, instance := setupEmptyTestServer(t, RoleDestination)
	api := newFakeGroupsAPI(t, mux)
	visibilities := []gitlab.VisibilityValue{gitlab.PrivateVisibility, gitlab.InternalVisibility, gitlab.PublicVisibility}
	run := 0

	// ensure runs the case where the groups of existing are there, those of the bits of cached being known to the run.
	ensure := func(existing []gitlab.VisibilityValue, cached int, fallback gitlab.VisibilityValue) {
		run++

		names := []string{fmt.Sprintf("top%d", run), "mid", "leaf"}
		want := fallback

		for level, visibility := range existing {
			group := &gitlab.Group{ID: int64(1_000_000 + run*depth + level), FullPath: strings.Join(names[:level+1], "/"), Visibility: visibility}
			api.byPath[group.FullPath] = group
			want = visibility

			if cached&(1<<level) != 0 {
				instance.AddGroup(group)
			}
		}

		if _, err := instance.ensureGroup(strings.Join(names, "/"), fallback); err != nil {
			t.Fatal(err)
		}

		for level := len(existing); level < depth; level++ {
			path := strings.Join(names[:level+1], "/")
			if got := api.byPath[path]; got == nil || got.Visibility != want {
				t.Fatalf("%s was created as %+v below groups of visibilities %v, want visibility %s", path, got, existing, want)
			}
		}
	}

	var enumerate func(existing []gitlab.VisibilityValue)

	enumerate = func(existing []gitlab.VisibilityValue) {
		for cached := range 1 << len(existing) {
			for _, fallback := range visibilities {
				ensure(existing, cached, fallback)
			}
		}

		if len(existing) == depth {
			return
		}

		for _, visibility := range visibilities {
			enumerate(append(existing[:len(existing):len(existing)], visibility))
		}
	}

	enumerate(nil)
}
