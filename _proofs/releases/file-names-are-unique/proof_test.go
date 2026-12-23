//proof:target internal/mirroring

package mirroring

import (
	"fmt"
	"math/rand/v2"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestProofFileNamesAreUnique plans random releases whose file names clash, with each other and with the names
// prefixed with a link ID.
func TestProofFileNamesAreUnique(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(27, 28))
	source := newReleaseAssetSource(mustParseURL(t, "https://gitlab.example.com/"), testProject)
	names := []string{"a", "1-a", "2-a", "1-1-a", "2-1-a", "a%20b", "a-b", "..", "3-3-a", "é"}

	for run := range 20_000 {
		release := &gitlab.Release{TagName: "v1"}

		for _, id := range random.Perm(8)[:random.IntN(9)] {
			release.Assets.Links = append(release.Assets.Links, &gitlab.ReleaseLink{
				ID: int64(id), Name: "link",
				URL: fmt.Sprintf("https://gitlab.example.com/%s/-/jobs/%d/artifacts/raw/%s", testProject.PathWithNamespace, id, names[random.IntN(len(names)-3)]),
				DirectAssetURL: fmt.Sprintf("https://gitlab.example.com/%s/-/releases/v1/downloads/%s", testProject.PathWithNamespace,
					names[random.IntN(len(names))]),
			})
		}

		linkOf := map[string]int64{}

		for _, plan := range planReleaseAssets(source, release) {
			if plan.Kind != releaseAssetInstanceFile {
				t.Fatalf("run %d: %s is not copied", run, plan.Link.URL)
			}

			if other, taken := linkOf[plan.Package.FileName]; taken {
				t.Fatalf("run %d: the links %d and %d are both stored as %q", run, other, plan.Link.ID, plan.Package.FileName)
			}

			linkOf[plan.Package.FileName] = plan.Link.ID
		}
	}
}
