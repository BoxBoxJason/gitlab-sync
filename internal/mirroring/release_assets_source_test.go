package mirroring

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

func TestProjectPathSegments(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"api/v4/projects/old%2Fapp/packages/generic/a/1/f": "old/app",
		"api/v4/projects/7/packages/generic/a/1/f":         "",
		"api/v4/projects/app/repository/archive":           "",
		"group/sub/old/-/jobs/1/artifacts/raw/f":           "group/sub/old",
		"group/old/uploads/abc/file.txt":                   "group/old",
		"-/project/7/uploads/abc/file.txt":                 "",
		"group/old/raw/file.txt":                           "",
	}

	for path, want := range tests {
		span, ok := projectPathSegments(strings.Split(path, "/"))
		if ok != (want != "") || span.fullPath != want {
			t.Errorf("projectPathSegments(%q) = (%q, %v), want %q", path, span.fullPath, ok, want)
		}
	}
}

func TestCurrentPath(t *testing.T) {
	t.Parallel()

	source := newReleaseAssetSource(mustParseURL(t, "https://gitlab.example.com/"), &gitlab.Project{ID: 7, PathWithNamespace: "group/app"})
	source.formerPaths["group/old"] = struct{}{}

	tests := map[string]string{
		"api/v4/projects/group%2FOld/packages/generic/a/1/f": "api/v4/projects/7/packages/generic/a/1/f",
		"group/old/-/jobs/1/artifacts/raw/f":                 "group/app/-/jobs/1/artifacts/raw/f",
		"group/old/uploads/abc/file.txt":                     "group/app/uploads/abc/file.txt",
		"group/other/-/jobs/1/artifacts/raw/f":               "group/other/-/jobs/1/artifacts/raw/f",
		"api/v4/projects/999/repository/archive":             "api/v4/projects/999/repository/archive",
	}

	for path, want := range tests {
		if got := source.currentPath(path); got != want {
			t.Errorf("currentPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestRedirectedProjectID(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleSource)
	followed := false

	mux.HandleFunc("GET /api/v4/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("id") {
		case "group/old":
			// GitLab redirects to its external URL, which the client may not reach.
			w.Header().Set("Location", "https://external.invalid/api/v4/projects/1")
			w.WriteHeader(http.StatusMovedPermanently)
		case "group/elsewhere":
			http.Redirect(w, r, "/somewhere", http.StatusFound)
		case "1":
			followed = true

			writeJSONResponse(w, http.StatusOK, testProjectString)
		case "group/app":
			writeJSONResponse(w, http.StatusOK, testProjectString)
		default:
			http.NotFound(w, r)
		}
	})

	tests := map[string]int64{"group/old": 1, "group/elsewhere": 0, "group/app": 0, "group/missing": 0}
	for path, want := range tests {
		if got := instance.redirectedProjectID(path); got != want {
			t.Errorf("redirectedProjectID(%q) = %d, want %d", path, got, want)
		}
	}

	if followed {
		t.Error("the redirect was followed")
	}
}

func TestReleaseLinksThroughAFormerPathAreCopied(t *testing.T) { //nolint:paralleltest // asserts on the process-wide error tally (helpers.ExitCode)
	helpers.ResetReported()
	t.Cleanup(helpers.ResetReported)

	s := newReleaseAssetsTestServers(t)
	s.serveSourceFiles()
	s.sourceMux.HandleFunc("GET /api/v4/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("id") {
		case "test/group/old":
			w.Header().Set("Location", fmt.Sprintf("https://external.invalid/api/v4/projects/%d", testProject.ID))
			w.WriteHeader(http.StatusMovedPermanently)
		case "test/group/other":
			w.Header().Set("Location", "https://external.invalid/api/v4/projects/999")
			w.WriteHeader(http.StatusMovedPermanently)
		default:
			http.NotFound(w, r)
		}
	})

	root := s.sourceRoot()
	otherProjectURL := root + "test/group/other/-/jobs/42/artifacts/raw/dist/report.txt"
	release := &gitlab.Release{TagName: "v1.0.0"}
	release.Assets.Links = []*gitlab.ReleaseLink{
		{ID: 1, Name: "app-linux", URL: root + "api/v4/projects/test%2Fgroup%2Fold/packages/generic/app/1.0.0/app-linux.tar.gz"},
		{ID: 2, Name: "report", URL: root + "test/group/old/-/jobs/42/artifacts/raw/dist/report.txt?inline=false"},
		{ID: 3, Name: "other", URL: otherProjectURL},
	}

	s.destination.MirrorReleaseAssets(s.source, testProject, testProject2, release, nil, nil)

	if got := helpers.ExitCode(); got != 0 {
		t.Fatalf("unexpected error when mirroring the assets: exit code %d", got)
	}

	wantUploads := map[string]string{
		"app/1.0.0/app-linux.tar.gz":       "package-content",
		"release-assets/v1.0.0/report.txt": "report-content",
	}
	for file, content := range wantUploads {
		if s.uploads[file] != content {
			t.Errorf("upload %s = %q, want %q (uploads: %v)", file, s.uploads[file], content, s.uploads)
		}
	}

	if len(s.uploads) != len(wantUploads) {
		t.Errorf("expected %d uploads, got %v", len(wantUploads), s.uploads)
	}

	if link := s.linksByName()["other"]; link["url"] != otherProjectURL {
		t.Errorf("link to another project = %v, want the source URL unchanged", link)
	}
}
