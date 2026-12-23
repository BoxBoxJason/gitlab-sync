//proof:target internal/mirroring

package mirroring

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestProofProjectsStayDistinct plans random links to the package files of several projects, each named by ID or by
// path. Two copies with the same destination file come from the same source file, of the mirrored project.
func TestProofProjectsStayDistinct(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(29, 30))
	source := newReleaseAssetSource(mustParseURL(t, "https://gitlab.example.com/"), testProject)
	// The first ones are the mirrored project, the others are not.
	projects := []string{"1", "test%2Fgroup%2Fproject", "TEST%2fgroup%2Fproject", "2", "11", "test%2Fgroup%2Fproject2", "test%2Fgroup", "other%2F..%2F1"}
	copied, external := 0, 0

	for run := range 20_000 {
		release := &gitlab.Release{TagName: "v1"}
		// fileOf maps the ID of a link to the file it points to.
		fileOf := map[int64]string{}

		for id := range int64(random.IntN(8)) {
			project := random.IntN(len(projects))
			file := fmt.Sprintf("%d/%d.0/file%d", random.IntN(2), random.IntN(2), random.IntN(2))
			release.Assets.Links = append(release.Assets.Links, &gitlab.ReleaseLink{ID: id, URL: "https://gitlab.example.com/api/v4/projects/" + projects[project] + "/packages/generic/" + file})

			owner := projects[project]
			if project < 3 {
				owner = projects[0]
			}

			fileOf[id] = owner + "/" + file
		}

		copies := map[genericPackageFile]string{}

		for _, plan := range planReleaseAssets(source, release) {
			key, isCopied := destinationPackageFileKey(plan)
			if !isCopied {
				external++

				continue
			}

			copied++

			file := fileOf[plan.Link.ID]
			if !strings.HasPrefix(file, projects[0]+"/") {
				t.Fatalf("run %d: %s, of another project, is copied", run, plan.Link.URL)
			}

			if other, taken := copies[key]; taken && other != file {
				t.Fatalf("run %d: %s and %s are both copied to %+v", run, other, file, key)
			}

			copies[key] = file
		}
	}

	if copied == 0 || external == 0 {
		t.Fatalf("%d files copied, %d left out: both cases must occur", copied, external)
	}
}
