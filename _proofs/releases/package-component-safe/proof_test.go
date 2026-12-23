//proof:target internal/mirroring

package mirroring

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

// TestProofPackageComponentSafe sanitizes every string of up to 5 characters of a small alphabet, and random bytes.
func TestProofPackageComponentSafe(t *testing.T) {
	t.Parallel()

	allowed := regexp.MustCompile(`\A[A-Za-z0-9._+~-]*\z`)
	check := func(value string) {
		got := sanitizePackageComponent(value)
		if !allowed.MatchString(got) || strings.Contains(got, "..") || strings.HasPrefix(got, ".") || strings.HasSuffix(got, ".") {
			t.Fatalf("sanitizePackageComponent(%q) = %q", value, got)
		}

		if again := sanitizePackageComponent(got); again != got {
			t.Fatalf("sanitizePackageComponent(%q) = %q, then %q", value, got, again)
		}
	}

	var enumerate func(prefix string, length int)

	enumerate = func(prefix string, length int) {
		check(prefix)

		if length == 0 {
			return
		}

		for _, next := range []string{".", "/", "a", "Z", "0", "+", "~", "é", "\x00", "\xff"} {
			enumerate(prefix+next, length-1)
		}
	}

	enumerate("", 5)

	random := rand.New(rand.NewPCG(23, 24))

	for range 100_000 {
		value := make([]byte, random.IntN(20))
		for i := range value {
			value[i] = byte(random.IntN(256))
			if random.IntN(2) == 0 {
				value[i] = '.'
			}
		}

		check(string(value))
	}
}
