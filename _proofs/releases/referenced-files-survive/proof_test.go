//proof:target internal/mirroring

package mirroring

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestProofReferencedFilesSurvive cleans up every kind of destination link with random referenced files. The files
// deleted are those the link names, and none when the file is referenced or not one of the destination project.
func TestProofReferencedFilesSurvive(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(31, 32))
	servers := newReleaseAssetsTestServers(t)
	files := []genericPackageFile{}

	for pkg := range 2 {
		listing := ""

		for file := range 3 {
			files = append(files, genericPackageFile{Name: fmt.Sprintf("p%d", pkg), Version: "1.0", FileName: fmt.Sprintf("f%d", file)})
			listing += fmt.Sprintf(`,{"id": %d, "file_name": "f%d"}`, pkg*3+file, file)
		}

		servers.setDestinationPackage(fmt.Sprintf("p%d", pkg), "1.0", pkg, "["+listing[1:]+"]")
	}

	base := servers.destination.Gitlab.BaseURL().String()
	projects := map[string]bool{"2": true, "test%2Fgroup%2Fgroup2%2Fproject2": true, "1": false, "22": false}

	for run := range 100 {
		referenced := map[genericPackageFile]struct{}{}

		for _, file := range files {
			if random.IntN(2) == 0 {
				referenced[file] = struct{}{}
			}
		}

		for index, file := range files {
			for project, own := range projects {
				servers.mu.Lock()
				servers.deletedFiles = nil
				servers.mu.Unlock()

				link := &gitlab.ReleaseLink{URL: fmt.Sprintf("%sprojects/%s/packages/generic/%s/%s/%s", base, project, file.Name, file.Version, file.FileName)}

				err := servers.destination.deleteLinkedPackageFile(testProject2, link, referenced)
				if err != nil {
					t.Fatal(err)
				}

				var want []string
				if _, used := referenced[file]; own && !used {
					want = []string{fmt.Sprintf("%d/%d", index/3, index)}
				}

				if deleted := servers.deletedFileList(); !slices.Equal(deleted, want) {
					t.Fatalf("run %d: the link %s deleted %v, want %v (referenced: %v)", run, link.URL, deleted, want, referenced)
				}
			}
		}
	}
}
