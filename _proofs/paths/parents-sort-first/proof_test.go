//proof:target internal/mirroring

package mirroring

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// TestProofParentsSortFirst orders random destination groups as CreateGroups does: no path comes after one nested in
// it. The segments hold characters that sort before "/".
func TestProofParentsSortFirst(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(19, 20))
	segments := []string{"a", "a-b", "a.b", "a b", "a_b", "A", "é", "0"}
	source := &GitlabInstance{}

	for range 20_000 {
		mapping := &mirrorcfg.MirrorMapping{Groups: map[string]*mirrorcfg.MirroringOptions{}}
		wanted := map[string]struct{}{}

		for index := range random.IntN(10) {
			path := make([]string, 1+random.IntN(4))
			for i := range path {
				path[i] = segments[random.IntN(len(segments))]
			}

			destination := strings.Join(path, "/")
			wanted[destination] = struct{}{}
			mapping.Groups[strconv.Itoa(index)] = &mirrorcfg.MirroringOptions{DestinationPath: destination}
		}

		sorted := source.reverseGroupMirrorMap(mapping).destinationPaths
		if len(sorted) != len(wanted) {
			t.Fatalf("%d destination groups ordered, want %d", len(sorted), len(wanted))
		}

		for index, path := range sorted {
			for _, earlier := range sorted[:index] {
				if strings.HasPrefix(earlier, path+"/") {
					t.Fatalf("%q is created before its parent %q", earlier, path)
				}
			}
		}
	}
}
