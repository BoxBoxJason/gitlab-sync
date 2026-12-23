//proof:target internal/mirroring

package mirroring

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// TestProofRootFiltersCover computes the roots of random filters: each root is a filter, and every filter is one or is
// nested in exactly one.
func TestProofRootFiltersCover(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(17, 18))
	segments := []string{"a", "ab", "b", "a-b"}

	for range 50_000 {
		filters := map[string]struct{}{}

		for range random.IntN(8) {
			path := make([]string, 1+random.IntN(4))
			for i := range path {
				path[i] = segments[random.IntN(len(segments))]
			}

			filters[strings.Join(path, "/")] = struct{}{}
		}

		roots := rootGroupFilters(filters)

		for _, root := range roots {
			if _, isFilter := filters[root]; !isFilter {
				t.Fatalf("the root %q is not one of the filters %v", root, filters)
			}
		}

		for filter := range filters {
			covering := slices.DeleteFunc(slices.Clone(roots), func(root string) bool {
				return filter != root && !strings.HasPrefix(filter, root+"/")
			})
			if len(covering) != 1 {
				t.Fatalf("%q is under the roots %v of %v", filter, covering, filters)
			}
		}
	}
}
