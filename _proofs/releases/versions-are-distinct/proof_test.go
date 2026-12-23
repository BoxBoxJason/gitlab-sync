//proof:target internal/mirroring

package mirroring

import (
	"math/rand/v2"
	"testing"
)

// TestProofVersionsAreDistinct computes the versions of every tag of up to 4 characters of a small alphabet and of
// random longer ones, and those of the versions themselves, which are valid tags: two tags never share one.
func TestProofVersionsAreDistinct(t *testing.T) {
	t.Parallel()

	tagOf := map[string]string{}

	claim := func(tag string) string {
		version := releaseAssetVersion(tag)
		if version == "" || sanitizePackageComponent(version) != version {
			t.Fatalf("the tag %q has the version %q, which is not a valid one", tag, version)
		}

		if other, taken := tagOf[version]; taken && other != tag {
			t.Fatalf("the tags %q and %q have the version %q", other, tag, version)
		}

		tagOf[version] = tag

		return version
	}

	add := func(tag string) {
		claim(claim(claim(tag)))
	}

	alphabet := []string{"v", "1", ".", "/", "-", "+", "é"}

	var enumerate func(prefix string, length int)

	enumerate = func(prefix string, length int) {
		add(prefix)

		if length == 0 {
			return
		}

		for _, next := range alphabet {
			enumerate(prefix+next, length-1)
		}
	}

	enumerate("", 4)

	random := rand.New(rand.NewPCG(25, 26))

	for range 50_000 {
		tag := ""
		for range 5 + random.IntN(20) {
			tag += alphabet[random.IntN(len(alphabet))]
		}

		add(tag)
	}
}
