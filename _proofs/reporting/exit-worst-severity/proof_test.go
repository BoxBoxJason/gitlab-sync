//proof:target pkg/helpers

package helpers

import (
	"errors"
	"math/rand/v2"
	"sync"
	"testing"
)

// TestProofExitWorstSeverity reports random errors from concurrent goroutines: once they all returned, the exit code
// is the one of the worst.
func TestProofExitWorstSeverity(t *testing.T) { //nolint:paralleltest // uses the process-wide tally
	t.Cleanup(ResetReported)

	random := rand.New(rand.NewPCG(9, 10))
	codes := map[Severity]int{SeverityNone: ExitOK, SeverityNonBlocking: ExitNonBlocking, SeverityBlocking: ExitBlocking}
	err := errors.New("failed")

	for run := range 5000 {
		ResetReported()

		var (
			reports sync.WaitGroup
			worst   Severity
		)

		start := make(chan struct{})

		for range random.IntN(12) {
			// Blocking errors are rare, so that runs without any occur.
			severity := []Severity{SeverityNone, SeverityNonBlocking, SeverityNonBlocking, SeverityNone, SeverityBlocking}[random.IntN(5)]
			worst = max(worst, severity)

			reports.Go(func() {
				<-start

				switch severity {
				case SeverityBlocking:
					ReportBlocking(err)
				case SeverityNonBlocking:
					Report(err)
				default:
					Report(nil)
				}
			})
		}

		close(start)
		reports.Wait()

		if got := ExitCode(); got != codes[worst] {
			t.Fatalf("run %d: exit code %d, want %d", run, got, codes[worst])
		}
	}
}
