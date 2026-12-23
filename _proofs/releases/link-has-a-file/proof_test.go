//proof:target internal/mirroring

package mirroring

import (
	"fmt"
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestProofLinkHasAFile mirrors a package file link for every state of the destination copy, of the source listing, of
// the download, of the upload and of the destination link. A link is only written when the destination holds the file,
// and only to the URL of the copy.
func TestProofLinkHasAFile(t *testing.T) {
	t.Parallel()

	const sourceFile = `{"id": 1, "file_name": "app", "size": 7, "file_sha256": "aa"}`

	written := 0

	for _, copyFile := range []string{"", sourceFile, `{"id": 1, "file_name": "app", "size": 7, "file_sha256": "bb"}`} {
		for _, listed := range []bool{true, false} {
			for _, download := range []int{http.StatusOK, http.StatusNotFound, http.StatusForbidden} {
				for _, uploaded := range []bool{true, false} {
					for _, linked := range []string{"none", "copy", "elsewhere"} {
						servers := newReleaseAssetsTestServers(t)
						state := fmt.Sprintf("copy %q, source listed %t, download %d, uploaded %t, link %s", copyFile, listed, download, uploaded, linked)

						if copyFile != "" {
							servers.setDestinationPackage("app", "1.0", 5, "["+copyFile+"]")
						}

						serveLinkedFile(servers, listed, sourceFile, download, uploaded)

						file := genericPackageFile{ProjectID: "1", Name: "app", Version: "1.0", FileName: "app"}
						copyURL := genericPackageFileURL(servers.destination.Gitlab, testProject2, file)
						plan := &releaseAssetPlan{
							Link: &gitlab.ReleaseLink{Name: "app"}, SourceURL: mustParseURL(t, servers.sourceRoot()+"app"),
							SourceProject: testProject, Package: file, Kind: releaseAssetGenericPackage,
						}

						var existing *gitlab.ReleaseLink

						switch linked {
						case "copy":
							existing = &gitlab.ReleaseLink{ID: 3, URL: copyURL}
						case "elsewhere":
							existing = &gitlab.ReleaseLink{ID: 3, URL: "https://example.com/app"}
						default:
						}

						err := servers.destination.mirrorGenericPackageAsset(servers.source, testProject2, "v1", plan, existing)

						_, sent := servers.uploads["app/1.0/app"]
						held := sent || (copyFile != "" && len(servers.deletedFiles) == 0)
						links := append(servers.createdLinks, servers.updatedLinks...)

						if len(links) > 0 && !held {
							t.Errorf("%s: linked to a file the destination does not hold", state)
						}

						for _, link := range links {
							written++

							if link["url"] != copyURL || err != nil {
								t.Errorf("%s: linked to %v (%v), want %s", state, link["url"], err, copyURL)
							}
						}

						copied := copyFile == sourceFile && listed || download == http.StatusOK && uploaded
						if want := copied && linked != "copy"; want != (len(links) == 1) {
							t.Errorf("%s: %d links written (%v)", state, len(links), err)
						}
					}
				}
			}
		}
	}

	if written == 0 {
		t.Fatal("no link was written")
	}
}

// serveLinkedFile serves the package file app/1.0/app of the source, and its upload to the destination.
func serveLinkedFile(servers *releaseAssetsTestServers, listed bool, sourceFile string, download int, uploaded bool) {
	servers.sourceMux.HandleFunc("GET /api/v4/projects/1/packages", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONResponse(w, http.StatusOK, `[{"id": 9, "name": "app", "version": "1.0"}]`)
	})
	servers.sourceMux.HandleFunc("GET /api/v4/projects/1/packages/9/package_files", func(w http.ResponseWriter, _ *http.Request) {
		if listed {
			writeJSONResponse(w, http.StatusOK, "["+sourceFile+"]")
		} else {
			writeJSONResponse(w, http.StatusOK, "[]")
		}
	})
	servers.sourceMux.HandleFunc("GET /api/v4/projects/1/packages/generic/app/1.0/app", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONResponse(w, download, "content")
	})

	if !uploaded {
		servers.destinationMux.HandleFunc("PUT /api/v4/projects/2/packages/generic/app/1.0/app", func(w http.ResponseWriter, _ *http.Request) {
			writeJSONResponse(w, http.StatusForbidden, `{"message": "403 Forbidden"}`)
		})
	}
}
