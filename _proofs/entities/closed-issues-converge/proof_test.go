//proof:target internal/mirroring

package mirroring

import (
	"math/rand/v2"
	"strconv"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// randomIssues returns up to 6 issues, open or closed, sharing few titles and descriptions.
func randomIssues(random *rand.Rand) []*gitlab.Issue {
	issues := make([]*gitlab.Issue, random.IntN(7))
	for i := range issues {
		issues[i] = &gitlab.Issue{
			Title: strconv.Itoa(random.IntN(3)), Description: strconv.Itoa(random.IntN(2)),
			State: []string{"opened", "closed"}[random.IntN(2)],
		}
	}

	return issues
}

// TestProofClosedIssuesConverge closes what issuesToClose returns: the open copies of the issues that are all closed
// at the source, and no other. A second run then closes nothing.
func TestProofClosedIssuesConverge(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(35, 36))

	for run := range 50_000 {
		source, destination := randomIssues(random), randomIssues(random)
		want := map[*gitlab.Issue]bool{}

		for _, issueCopy := range destination {
			originals, open := 0, 0

			for _, issue := range source {
				if issue.Title == issueCopy.Title && issue.Description == issueCopy.Description {
					originals++

					if issue.State == "opened" {
						open++
					}
				}
			}

			if issueCopy.State == "opened" && originals > 0 && open == 0 {
				want[issueCopy] = true
			}
		}

		closing := issuesToClose(source, destination)
		if len(closing) != len(want) {
			t.Fatalf("run %d: %d issues to close, want %d", run, len(closing), len(want))
		}

		for _, issue := range closing {
			if !want[issue] {
				t.Fatalf("run %d: %+v must not be closed", run, issue)
			}

			issue.State = "closed"
		}

		if again := issuesToClose(source, destination); len(again) > 0 {
			t.Fatalf("run %d: %d issues left to close by the next run", run, len(again))
		}
	}
}
