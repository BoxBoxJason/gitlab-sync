package mirroring

import (
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

func TestPathInProject(t *testing.T) {
	t.Parallel()

	project := &gitlab.Project{ID: 7, PathWithNamespace: "group/app"}

	tests := map[string]bool{
		"api/v4/projects/7/packages/generic/app/1.0/bin":  true,
		"api/v4/projects/group%2Fapp/repository/archive":  true,
		"api/v4/projects/7/jobs/3/artifacts":              true,
		"api/v4/projects/7/jobs/artifacts/main/download":  true,
		"group/app/-/jobs/42/artifacts/raw/report.txt":    true,
		"group/app/-/releases/v1/downloads/bin":           true,
		"group/app/uploads/abc/file.txt":                  true,
		"-/project/7/uploads/abc/file.txt":                true,
		"api/v4/projects/999/repository/archive":          false,
		"api/v4/projects/7/variables":                     false,
		"api/v4/projects/7/jobs/3":                        false,
		"api/v4/projects/7/packages/../../999/repository": false,
		"api/v4/projects/7/packages/%2E%2E/%2E%2E/999":    false,
		"api/v4/projects/7/packages/..%2F..%2F999":        false,
		"api/v4/users":                                 false,
		"other/app/-/jobs/1/artifacts/download":        false,
		"group/app/-/settings/ci_cd":                   false,
		"group/app-secret/-/jobs/1/artifacts/download": false,
		"-/project/999/uploads/abc/file.txt":           false,
	}

	for path, want := range tests {
		if got := pathInProject(path, project); got != want {
			t.Errorf("pathInProject(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestReleaseLinkToAnotherProjectIsNotCopied(t *testing.T) {
	t.Parallel()

	s := newReleaseAssetsTestServers(t)
	s.sourceMux.HandleFunc("GET /api/v4/projects/999/repository/archive", func(w http.ResponseWriter, r *http.Request) {
		if requireGet(w, r) {
			writeBody(w, "content of another project")
		}
	})

	linkURL := s.sourceRoot() + "api/v4/projects/999/repository/archive"
	release := &gitlab.Release{TagName: "v1"}
	release.Assets.Links = []*gitlab.ReleaseLink{{ID: 1, Name: "x", URL: linkURL}}

	s.destination.MirrorReleaseAssets(s.source, testProject, testProject2, release, nil, nil)

	if len(s.uploads) != 0 {
		t.Errorf("uploaded %v", s.uploads)
	}

	if link := s.linksByName()["x"]; link["url"] != linkURL {
		t.Errorf("link = %v, want the source URL unchanged", link)
	}
}

func TestRedirectOutOfTheProjectDropsTheToken(t *testing.T) {
	t.Parallel()

	s := newReleaseAssetsTestServers(t)
	s.sourceMux.HandleFunc("GET /test/group/project/-/releases/v1/downloads/x", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/v4/projects/999/repository/archive", http.StatusFound)
	})
	s.sourceMux.HandleFunc("GET /api/v4/projects/999/repository/archive", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(gitlab.AccessTokenHeaderName) != "" {
			writeBody(w, "content of another project")

			return
		}

		w.WriteHeader(http.StatusUnauthorized)
	})

	release := &gitlab.Release{TagName: "v1"}
	release.Assets.Links = []*gitlab.ReleaseLink{{ID: 1, Name: "x", URL: s.sourceRoot() + "test/group/project/-/releases/v1/downloads/x"}}

	plans := planReleaseAssets(newReleaseAssetSource(instanceRootURL(s.source.Gitlab), testProject), release)

	_, err := s.destination.copyReleaseAssetFile(s.source, testProject2, plans[0])
	if err == nil || len(s.uploads) != 0 {
		t.Errorf("err = %v, uploads = %v, want a refused download", err, s.uploads)
	}
}
