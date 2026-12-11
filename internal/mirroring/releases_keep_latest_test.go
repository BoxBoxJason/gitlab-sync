package mirroring

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

func releaseAt(tag, releasedAt, createdAt string) *gitlab.Release {
	release := &gitlab.Release{TagName: tag}

	if releasedAt != "" {
		parsed, err := time.Parse(time.RFC3339, releasedAt)
		if err != nil {
			panic(err)
		}

		release.ReleasedAt = &parsed
	}

	if createdAt != "" {
		parsed, err := time.Parse(time.RFC3339, createdAt)
		if err != nil {
			panic(err)
		}

		release.CreatedAt = &parsed
	}

	return release
}

func tagsOf(releases []*gitlab.Release) []string {
	tags := make([]string, 0, len(releases))
	for _, release := range releases {
		tags = append(tags, release.TagName)
	}

	return tags
}

func TestSelectLatestReleases(t *testing.T) {
	t.Parallel()

	releases := []*gitlab.Release{
		releaseAt("v1", "2024-01-01T00:00:00Z", "2024-01-01T00:00:00Z"),
		nil,
		releaseAt("v3", "2024-03-01T00:00:00Z", "2024-03-01T00:00:00Z"),
		releaseAt("v2", "2024-02-01T00:00:00Z", "2024-02-01T00:00:00Z"),
	}

	tests := []struct {
		name       string
		releases   []*gitlab.Release
		want       []string
		wantSkip   []string
		keepLatest int
	}{
		{name: "newest N", releases: releases, keepLatest: 2, want: []string{"v3", "v2"}, wantSkip: []string{"v1"}},
		{name: "zero keeps all", releases: releases, keepLatest: 0, want: []string{"v1", "v3", "v2"}},
		{name: "negative keeps all", releases: releases, keepLatest: -1, want: []string{"v1", "v3", "v2"}},
		{name: "N above the count keeps all", releases: releases, keepLatest: 10, want: []string{"v3", "v2", "v1"}},
		{
			name: "ties broken by created_at then tag name",
			releases: []*gitlab.Release{
				releaseAt("a", "2024-01-01T00:00:00Z", "2024-01-01T00:00:00Z"),
				releaseAt("c", "2024-01-01T00:00:00Z", "2024-01-02T00:00:00Z"),
				releaseAt("b", "2024-01-01T00:00:00Z", "2024-01-02T00:00:00Z"),
				releaseAt("z", "", ""),
			},
			keepLatest: 3,
			want:       []string{"c", "b", "a"},
			wantSkip:   []string{"z"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			window := selectLatestReleases(tt.releases, tt.keepLatest)
			if got := tagsOf(window.Kept); !slices.Equal(got, tt.want) {
				t.Errorf("kept = %v, want %v", got, tt.want)
			}

			if got := tagsOf(window.Skipped); !slices.Equal(got, tt.wantSkip) {
				t.Errorf("skipped = %v, want %v", got, tt.wantSkip)
			}
		})
	}
}

// keepLatestServers prepares a source with three releases (v3 newest, with a package
// link) and a destination holding v1 (old, shares the app-linux file with v3, has its
// own file), v3 (up to date) and v0.5.0 (unknown to the source).
func keepLatestServers(t *testing.T) *releaseAssetsTestServers {
	t.Helper()

	s := newReleaseAssetsTestServers(t)
	s.serveSourceFiles()
	s.setDestinationPackage("app", "1.0.0", 20, fmt.Sprintf(`[{"id": 200, "file_name": "app-linux.tar.gz", "size": 15, "file_sha256": %q}]`, sourcePackageFileSHA256))
	s.setDestinationPackage("release-assets", "v1.0.0", 21, `[{"id": 210, "file_name": "only-v1.bin", "size": 1}]`)

	sourceLink := fmt.Sprintf(`{"id": 1, "name": "app-linux", "url": "%sapi/v4/projects/%d/packages/generic/app/1.0.0/app-linux.tar.gz", "link_type": "package"}`, s.sourceRoot(), testProject.ID)
	serveReleases(s.sourceMux, testProject, fmt.Sprintf(`[
		{"tag_name": "v1.0.0", "released_at": "2024-01-01T00:00:00Z", "created_at": "2024-01-01T00:00:00Z", "assets": {"links": [%[1]s]}},
		{"tag_name": "v3.0.0", "released_at": "2024-03-01T00:00:00Z", "created_at": "2024-03-01T00:00:00Z", "assets": {"links": [%[1]s]}},
		{"tag_name": "v2.0.0", "released_at": "2024-02-01T00:00:00Z", "created_at": "2024-02-01T00:00:00Z"}
	]`, sourceLink))

	destinationAPI := s.destination.Gitlab.BaseURL().String()
	serveReleases(s.destinationMux, testProject2, fmt.Sprintf(`[
		{"tag_name": "v1.0.0", "released_at": "2024-01-01T00:00:00Z", "assets": {"links": [
			{"id": 10, "name": "app-linux", "url": %[1]q},
			{"id": 11, "name": "only-v1", "url": "%[2]sprojects/%[3]d/packages/generic/release-assets/v1.0.0/only-v1.bin"}
		]}},
		{"tag_name": "v3.0.0", "released_at": "2024-03-01T00:00:00Z", "assets": {"links": [{"id": 12, "name": "app-linux", "url": %[1]q}]}},
		{"tag_name": "v0.5.0", "released_at": "2023-01-01T00:00:00Z"}
	]`, s.destinationPackageURL(), destinationAPI, testProject2.ID))

	return s
}

func TestMirrorReleasesKeepLatestDeletesOutOfWindowReleases(t *testing.T) { //nolint:paralleltest // asserts on the process-wide error tally (helpers.ExitCode)
	helpers.ResetReported()
	t.Cleanup(helpers.ResetReported)

	s := keepLatestServers(t)

	s.destination.MirrorReleases(s.source, testProject, testProject2, ReleasesMirroringOptions{MirrorAssets: true, KeepLatest: 2})

	if got := helpers.ExitCode(); got != 0 {
		t.Fatalf("unexpected error: exit code %d", got)
	}

	if want := []string{"v2.0.0"}; !slices.Equal(s.createdReleases, want) {
		t.Errorf("created releases = %v, want %v", s.createdReleases, want)
	}

	if want := []string{"v0.5.0", "v1.0.0"}; !slices.Equal(s.deletedReleasesCopy(), want) {
		t.Errorf("deleted releases = %v, want %v", s.deletedReleasesCopy(), want)
	}

	// The file shared with the kept v3.0.0 stays, the one only v1.0.0 used goes.
	if want := []string{"21/210"}; !slices.Equal(s.deletedFileList(), want) {
		t.Errorf("deleted files = %v, want %v", s.deletedFileList(), want)
	}
}

func TestMirrorReleasesKeepLatestWithoutAssets(t *testing.T) { //nolint:paralleltest // asserts on the process-wide error tally (helpers.ExitCode)
	helpers.ResetReported()
	t.Cleanup(helpers.ResetReported)

	s := keepLatestServers(t)

	s.destination.MirrorReleases(s.source, testProject, testProject2, ReleasesMirroringOptions{KeepLatest: 2})

	if got := helpers.ExitCode(); got != 0 {
		t.Fatalf("unexpected error: exit code %d", got)
	}

	if want := []string{"v2.0.0"}; !slices.Equal(s.createdReleases, want) {
		t.Errorf("created releases = %v, want %v", s.createdReleases, want)
	}

	if want := []string{"v0.5.0", "v1.0.0"}; !slices.Equal(s.deletedReleasesCopy(), want) {
		t.Errorf("deleted releases = %v, want %v", s.deletedReleasesCopy(), want)
	}

	if len(s.uploads) != 0 || len(s.linksByName()) != 0 {
		t.Errorf("assets must not be mirrored, got uploads %v and links %v", s.uploads, s.linksByName())
	}
}

func TestMirrorReleasesKeepLatestZeroKeepsAll(t *testing.T) { //nolint:paralleltest // asserts on the process-wide error tally (helpers.ExitCode)
	helpers.ResetReported()
	t.Cleanup(helpers.ResetReported)

	s := keepLatestServers(t)

	s.destination.MirrorReleases(s.source, testProject, testProject2, ReleasesMirroringOptions{})

	if got := helpers.ExitCode(); got != 0 {
		t.Fatalf("unexpected error: exit code %d", got)
	}

	if want := []string{"v2.0.0"}; !slices.Equal(s.createdReleases, want) {
		t.Errorf("created releases = %v, want %v", s.createdReleases, want)
	}

	if len(s.deletedReleasesCopy()) != 0 || len(s.deletedFileList()) != 0 {
		t.Errorf("nothing must be deleted, got releases %v and files %v", s.deletedReleasesCopy(), s.deletedFileList())
	}
}

// captureStdout returns what fn writes to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	original := os.Stdout
	os.Stdout = writer

	defer func() { os.Stdout = original }()

	fn()

	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}

	out, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}

	return string(out)
}

func TestDryRunReleasesKeepLatest(t *testing.T) { //nolint:paralleltest // swaps the process-wide os.Stdout
	s := keepLatestServers(t)
	s.destination.AddProject(testProject2)

	var err error

	out := captureStdout(t, func() {
		err = s.destination.DryRunReleases(s.source, testProject, &mirrorcfg.MirroringOptions{
			DestinationPath:          testProject2.PathWithNamespace,
			MirrorReleases:           new(true),
			MirrorReleasesKeepLatest: new(2),
		})
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, want := range []string{
		"Release v3.0.0 will be created",
		"Release v2.0.0 will be created",
		"Release v1.0.0 will be skipped",
		"Release v1.0.0 will be deleted",
		"Release v0.5.0 will be deleted",
	} {
		if !containsLine(out, want) {
			t.Errorf("dry run output misses %q:\n%s", want, out)
		}
	}

	if containsLine(out, "Release v3.0.0 will be deleted") || containsLine(out, "Release v2.0.0 will be skipped") {
		t.Errorf("kept releases must not be skipped or deleted:\n%s", out)
	}

	if len(s.deletedReleasesCopy()) != 0 || len(s.createdReleases) != 0 {
		t.Error("dry run must not write anything to the destination")
	}
}

func containsLine(out, fragment string) bool {
	return slices.ContainsFunc(strings.Split(out, "\n"), func(line string) bool { return strings.Contains(line, fragment) })
}
