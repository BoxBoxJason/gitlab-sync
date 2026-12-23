//proof:target internal/mirroring

package mirroring

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// closestFilterPaths returns every path of up to 3 segments. Some segments are prefixes of others.
func closestFilterPaths() []string {
	segments := []string{"a", "ab", "b"}
	paths := append([]string(nil), segments...)

	for start, depth := 0, 1; depth < 3; depth++ {
		end := len(paths)
		for _, parent := range paths[start:end] {
			for _, segment := range segments {
				paths = append(paths, parent+"/"+segment)
			}
		}

		start = end
	}

	return paths
}

// TestProofClosestGroupFilter looks every path up in random filters: both functions return the longest filter that is
// the path or an ancestor of it, and nothing when there is none.
func TestProofClosestGroupFilter(t *testing.T) {
	t.Parallel()

	paths := closestFilterPaths()
	random := rand.New(rand.NewPCG(15, 16))

	for range 5000 {
		filters := map[string]struct{}{}
		for range random.IntN(6) {
			filters[paths[random.IntN(len(paths))]] = struct{}{}
		}

		for _, path := range paths {
			want := ""

			for filter := range filters {
				if (path == filter || strings.HasPrefix(path, filter+"/")) && len(filter) > len(want) {
					want = filter
				}
			}

			if got, ok := closestGroupFilter(path, filters); got != want || ok != (want != "") {
				t.Fatalf("closestGroupFilter(%q, %v) = %q, %t, want %q", path, filters, got, ok, want)
			}

			if got, ok := helpers.MatchPathAgainstFilters(path, nil, filters); got != want || ok != (want != "") {
				t.Fatalf("MatchPathAgainstFilters(%q, %v) = %q, %t, want %q", path, filters, got, ok, want)
			}

			if got, ok := helpers.MatchPathAgainstFilters(path, map[string]struct{}{path: {}}, filters); got != "" || !ok {
				t.Fatalf("MatchPathAgainstFilters(%q) = %q, %t for an allowed path", path, got, ok)
			}
		}
	}
}
