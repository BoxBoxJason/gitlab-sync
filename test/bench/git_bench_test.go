//go:build bench

// Package bench measures the git side of a mirroring run: what helpers.MirrorRepo
// costs for a repository with each git engine, against the native git client
// as a reference.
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

// engines are the git engines every mirroring benchmark runs with.
var engines = []string{helpers.GitEngineGoGit, helpers.GitEngineNative}

// forEachEngine runs benchmark once per git engine, as a sub-benchmark named
// after it. The native one is skipped without a recent enough git.
func forEachEngine(b *testing.B, benchmark func(b *testing.B)) {
	b.Helper()

	for _, engine := range engines {
		b.Run(engine, func(b *testing.B) {
			err := helpers.SetGitEngine(engine)
			if err != nil {
				b.Skip(err)
			}

			b.Cleanup(func() {
				resetErr := helpers.SetGitEngine(helpers.GitEngineAuto)
				if resetErr != nil {
					b.Log(resetErr)
				}
			})

			benchmark(b)
		})
	}
}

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
	forEachEngine(b, func(b *testing.B) {
		b.Helper()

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
	})
}

// BenchmarkMirrorUnchanged mirrors the source to a destination that already
// holds it, without cache: the cost of every later run of an unchanged project.
func BenchmarkMirrorUnchanged(b *testing.B) {
	forEachEngine(b, func(b *testing.B) {
		b.Helper()
		benchmarkMirrorAgain(b, nil, nil)
	})
}

// BenchmarkMirrorUnchangedCached is BenchmarkMirrorUnchanged with a warm --cache-dir.
func BenchmarkMirrorUnchangedCached(b *testing.B) {
	forEachEngine(b, func(b *testing.B) {
		b.Helper()
		benchmarkMirrorAgain(b, newCache(b), nil)
	})
}

// BenchmarkMirrorChanged mirrors the source to a destination that is missing one
// of its tags, without cache: the cost of a later run of a project that changed.
func BenchmarkMirrorChanged(b *testing.B) {
	forEachEngine(b, func(b *testing.B) {
		b.Helper()
		benchmarkMirrorAgain(b, nil, deleteARef)
	})
}

// BenchmarkMirrorChangedCached is BenchmarkMirrorChanged with a warm --cache-dir.
func BenchmarkMirrorChangedCached(b *testing.B) {
	forEachEngine(b, func(b *testing.B) {
		b.Helper()
		benchmarkMirrorAgain(b, newCache(b), deleteARef)
	})
}

// benchmarkMirrorAgain mirrors the source to a destination filled by a first
// mirroring. change, when not nil, alters the destination repository (given by
// its path) before every mirroring, out of the measure.
func benchmarkMirrorAgain(b *testing.B, cache *helpers.GitCache, change func(b *testing.B, destinationPath string)) {
	b.Helper()

	srv := setup(b)
	destination := srv.destination(b)
	b.Cleanup(func() { destination.remove(b) })

	mirror(b, cache, srv.source, destination.url)

	for b.Loop() {
		if change != nil {
			b.StopTimer()
			change(b, destination.path)
			b.StartTimer()
		}

		mirror(b, cache, srv.source, destination.url)
	}
}

// deleteARef deletes a branch or tag of the destination, which the next
// mirroring has to push again.
func deleteARef(b *testing.B, destinationPath string) {
	b.Helper()

	ref, err := gitOutput(b.Context(), destinationPath, "for-each-ref", "--count=1", "--format=%(refname)", "refs/tags", "refs/heads")
	if err != nil || ref == "" {
		b.Fatalf("no ref to delete in the destination: %v", err)
	}

	err = git(b.Context(), destinationPath, "update-ref", "-d", ref)
	if err != nil {
		b.Fatal(err)
	}
}

func newCache(b *testing.B) *helpers.GitCache {
	b.Helper()

	cache, err := helpers.NewGitCache(b.TempDir(), 0)
	if err != nil {
		b.Fatal(err)
	}

	return cache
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
