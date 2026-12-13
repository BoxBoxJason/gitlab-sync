//go:build bench

// Package bench measures the git side of a mirroring run: what helpers.MirrorRepo
// costs for a repository, against the native git client as a reference.
//
// The repositories are served over smart HTTP by git http-backend, on the
// loopback, so the figures are the cost of the git engine itself and not of a
// network. Run them with:
//
//	make bench
//
// GITLAB_SYNC_BENCH_REPO points at a bare repository to use instead of the
// synthetic one (GITLAB_SYNC_BENCH_COMMITS commits, 1500 by default).
package bench

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// mirror runs helpers.MirrorRepo the way a freemium mirroring run does, without
// credentials.
func mirror(b *testing.B, cache *helpers.GitCache, source, destination string) {
	b.Helper()

	err := helpers.MirrorRepo(cache, source, destination, nil, nil, helpers.MirrorPushOptions{}, nil)
	if err != nil {
		b.Fatal(err)
	}
}

// BenchmarkMirrorFirstCopy mirrors the source to an empty destination, without
// cache: the cost of a first run.
func BenchmarkMirrorFirstCopy(b *testing.B) {
	srv := setup(b)
	b.SetBytes(srv.sourceSize(b))

	for b.Loop() {
		b.StopTimer()

		destination := srv.destination(b)

		b.StartTimer()

		mirror(b, nil, srv.source, destination.url)

		b.StopTimer()
		destination.remove(b)
		b.StartTimer()
	}
}

// BenchmarkMirrorUnchanged mirrors the source to a destination that already
// holds it, without cache: the cost of every later run of an unchanged project.
func BenchmarkMirrorUnchanged(b *testing.B) {
	srv := setup(b)
	destination := srv.destination(b)
	b.Cleanup(func() { destination.remove(b) })

	mirror(b, nil, srv.source, destination.url)

	for b.Loop() {
		mirror(b, nil, srv.source, destination.url)
	}
}

// BenchmarkMirrorUnchangedCached is BenchmarkMirrorUnchanged with a warm --cache-dir.
func BenchmarkMirrorUnchangedCached(b *testing.B) {
	srv := setup(b)
	destination := srv.destination(b)
	b.Cleanup(func() { destination.remove(b) })

	cache, err := helpers.NewGitCache(b.TempDir(), 0)
	if err != nil {
		b.Fatal(err)
	}

	mirror(b, cache, srv.source, destination.url)

	for b.Loop() {
		mirror(b, cache, srv.source, destination.url)
	}
}

// BenchmarkReferenceNativeGitFirstCopy is the native git client doing what
// BenchmarkMirrorFirstCopy does, for comparison.
func BenchmarkReferenceNativeGitFirstCopy(b *testing.B) {
	srv := setup(b)
	b.SetBytes(srv.sourceSize(b))

	clone := filepath.Join(b.TempDir(), "clone.git")

	for b.Loop() {
		b.StopTimer()

		destination := srv.destination(b)

		b.StartTimer()

		err := git(b.Context(), "", "clone", "--quiet", "--mirror", srv.source, clone)
		if err == nil {
			// http.postBuffer avoids a chunked upload, which the CGI handler refuses.
			err = git(b.Context(), clone, "-c", "http.postBuffer=2000000000", "push", "--quiet", "--force", destination.url,
				"+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*")
		}

		if err != nil {
			b.Fatal(err)
		}

		b.StopTimer()
		destination.remove(b)

		err = os.RemoveAll(clone)
		if err != nil {
			b.Fatal(err)
		}

		b.StartTimer()
	}
}
