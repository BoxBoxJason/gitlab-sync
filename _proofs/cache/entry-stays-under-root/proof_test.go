//proof:target pkg/helpers

package helpers

import (
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"
)

// TestProofEntryStaysUnderRoot runs repoPath on every URL of up to 4 pieces and on random longer ones. An accepted
// URL gives a path made of the root and proper segments, the last one ending in .git.
func TestProofEntryStaysUnderRoot(t *testing.T) {
	t.Parallel()

	pieces := []string{"/", "..", ".", ":", "@", "\\", "%2e", "%2F", "%00", ".git", "a", "https://", "file://", " ", "?", "#", "é", "\x00"}
	cache := &GitCache{root: filepath.Join(string(filepath.Separator), "cache", "root")}
	accepted := 0

	check := func(rawURL string) {
		path, err := cache.repoPath(rawURL)
		if err != nil {
			return
		}

		accepted++

		below, found := strings.CutPrefix(path, cache.root+string(filepath.Separator))
		if !found || !strings.HasSuffix(path, cacheRepoSuffix) {
			t.Fatalf("%q is cached at %q", rawURL, path)
		}

		segments := strings.Split(below, string(filepath.Separator))
		if len(segments) < 2 {
			t.Fatalf("%q is cached at %q, which names no repository", rawURL, path)
		}

		for _, segment := range segments {
			if segment == "" || segment == "." || segment == ".." || strings.ContainsAny(segment, `/\`) {
				t.Fatalf("%q is cached at %q, which holds the segment %q", rawURL, path, segment)
			}
		}
	}

	var enumerate func(prefix string, length int)

	enumerate = func(prefix string, length int) {
		check(prefix)

		if length == 0 {
			return
		}

		for _, piece := range pieces {
			enumerate(prefix+piece, length-1)
		}
	}

	enumerate("", 4)

	random := rand.New(rand.NewPCG(1, 2))

	for range 100_000 {
		var rawURL strings.Builder

		for range 5 + random.IntN(10) {
			rawURL.WriteString(pieces[random.IntN(len(pieces))])
		}

		check(rawURL.String())
	}

	if accepted == 0 {
		t.Fatal("no URL was accepted")
	}
}
