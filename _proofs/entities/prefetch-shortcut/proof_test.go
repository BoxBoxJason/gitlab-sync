//proof:target internal/mirroring

package mirroring

import (
	"math/rand/v2"
	"slices"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
)

// TestProofPrefetchShortcut prefetches random issues, and releases tagged with their titles. When entitiesInSync
// answers true for the issues, the full mirroring would neither create nor close any. For the releases, it answers
// true exactly when none would be created.
func TestProofPrefetchShortcut(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(37, 38))
	synced := 0

	prefetch := func(project *gitlab.Project, issues []*gitlab.Issue) *GitlabInstance {
		keys := projectEntityKeys{FullPath: project.PathWithNamespace, Issues: &issueTitlesPage{}, Releases: &releaseTagsPage{}}
		for _, issue := range issues {
			keys.Issues.Nodes = append(keys.Issues.Nodes, issueTitle{Title: issue.Title, State: issue.State})
			keys.Releases.Nodes = append(keys.Releases.Nodes, releaseTag{TagName: issue.Title})
		}

		instance := &GitlabInstance{}
		instance.storeProjectDetails([]projectEntityKeys{keys})

		return instance
	}

	for run := range 50_000 {
		issues, copies := randomIssues(random), randomIssues(random)
		source, destination := prefetch(testProject, issues), prefetch(testProject2, copies)

		existing := issueTitleSet(copies)
		creates := slices.ContainsFunc(issues, func(issue *gitlab.Issue) bool {
			_, exists := existing[issue.Title]

			return !exists
		})

		if entitiesInSync(telemetry.EntityIssue, source, destination, testProject, testProject2) {
			synced++

			if closing := issuesToClose(issues, copies); creates || len(closing) > 0 {
				t.Fatalf("run %d: in sync, with issues to create: %t, and %d to close", run, creates, len(closing))
			}
		}

		if entitiesInSync(telemetry.EntityRelease, source, destination, testProject, testProject2) == creates {
			t.Fatalf("run %d: releases in sync: %t, with some to create: %t", run, creates, creates)
		}
	}

	if synced == 0 {
		t.Fatal("no issues were in sync")
	}
}
