//proof:target internal/mirroring

package mirroring

import (
	"math/rand/v2"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// TestProofNestedOptionsIgnoreOrigin stores the groups and projects below random configured groups, in random order
// and from random origins, as overlapping recursive fetches do. Each one takes the options and the destination of the
// closest configured group.
func TestProofNestedOptionsIgnoreOrigin(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(21, 22))
	paths := closestFilterPaths()

	for run := range 3000 {
		configured := map[string]*mirrorcfg.MirroringOptions{}
		mapping := &mirrorcfg.MirrorMapping{Projects: map[string]*mirrorcfg.MirroringOptions{}, Groups: map[string]*mirrorcfg.MirroringOptions{}}

		for range 1 + random.IntN(5) {
			path := paths[random.IntN(len(paths))]
			// The visibility tells the configured groups apart.
			configured[path] = &mirrorcfg.MirroringOptions{DestinationPath: "to-" + strings.ReplaceAll(path, "/", "-"), Visibility: &path}
			mapping.Groups[path] = configured[path]
		}

		instance := &GitlabInstance{Role: RoleSource, Groups: map[string]*gitlab.Group{}, Projects: map[string]*gitlab.Project{}}

		for _, index := range random.Perm(len(paths)) {
			path := paths[index]

			var origins []string

			for origin := range configured {
				if path == origin || strings.HasPrefix(path, origin+"/") {
					origins = append(origins, origin)
				}
			}

			if len(origins) == 0 {
				continue
			}

			origin := origins[random.IntN(len(origins))]
			instance.StoreGroup(&gitlab.Group{FullPath: path}, closestMappedGroup(path, origin, mapping), mapping)

			project := path + "/project"
			instance.storeProject(&gitlab.Project{PathWithNamespace: project}, closestMappedGroup(project, origin, mapping), mapping)

			closest := ""

			for _, candidate := range origins {
				if len(candidate) > len(closest) {
					closest = candidate
				}
			}

			want := configured[closest]
			destination := want.DestinationPath + strings.TrimPrefix(path, closest)

			if got := mapping.Groups[path]; got == nil || got.DestinationPath != destination || got.Visibility != want.Visibility {
				t.Fatalf("run %d: group %s fetched from %s has %+v, want the options of %s", run, path, origin, got, closest)
			}

			if got := mapping.Projects[project]; got == nil || got.DestinationPath != destination+"/project" || got.Visibility != want.Visibility {
				t.Fatalf("run %d: project %s fetched from %s has %+v, want the options of %s", run, project, origin, got, closest)
			}
		}
	}
}
