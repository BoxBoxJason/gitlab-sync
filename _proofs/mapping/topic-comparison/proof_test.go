//proof:target internal/mirrorcfg

package mirrorcfg

import (
	"math/rand/v2"
	"testing"
)

// TestProofTopicComparison compares every pair of subsets of 6 topics, in random orders: they match exactly when they
// are the same subset.
func TestProofTopicComparison(t *testing.T) {
	t.Parallel()

	topics := []string{"go", "Go", "", "ci", "docs", "ci/cd"}
	random := rand.New(rand.NewPCG(13, 14))

	list := func(subset int) []string {
		var chosen []string

		for _, index := range random.Perm(len(topics)) {
			if subset&(1<<index) != 0 {
				chosen = append(chosen, topics[index])
			}
		}

		return chosen
	}

	for first := range 1 << len(topics) {
		for second := range 1 << len(topics) {
			a, b := list(first), list(second)
			if got := StringArraysMatchValues(a, b); got != (first == second) {
				t.Fatalf("StringArraysMatchValues(%q, %q) = %t", a, b, got)
			}
		}
	}
}
