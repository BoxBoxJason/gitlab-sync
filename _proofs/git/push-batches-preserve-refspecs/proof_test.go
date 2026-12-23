//proof:target pkg/helpers

package helpers

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/config"
)

// TestProofPushBatchesPreserveRefspecs splits random lists: the batches concatenate to the input, none is empty, and
// only one refspec alone exceeds the limit.
func TestProofPushBatchesPreserveRefspecs(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(5, 6))

	for run := range 50_000 {
		refSpecs := make([]config.RefSpec, random.IntN(12))
		for i := range refSpecs {
			refSpecs[i] = config.RefSpec(fmt.Sprintf("%d:%s", i, strings.Repeat("r", random.IntN(12))))
		}

		limit := random.IntN(40)
		batches := refSpecBatches(refSpecs, limit)

		if joined := slices.Concat(batches...); !slices.Equal(joined, refSpecs) {
			t.Fatalf("run %d: %v was split into %v", run, refSpecs, batches)
		}

		for _, batch := range batches {
			size := 0
			for _, refSpec := range batch {
				size += len(refSpec) + 1
			}

			if len(batch) == 0 || (len(batch) > 1 && size > limit) {
				t.Fatalf("run %d: batch %v of %d bytes, the limit is %d", run, batch, size, limit)
			}
		}
	}
}
