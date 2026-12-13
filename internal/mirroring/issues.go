package mirroring

import (
	"fmt"

	"github.com/boxboxjason/gitlab-sync/internal/telemetry"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
)

const (
	issuesPerPage   = 100
	closeStateEvent = "close"
)

// ===========================================================================
//                         ISSUES MIRRORING FUNCTIONS                       //
// ===========================================================================

// ================
//	      GET
// ================

// FetchProjectIssues retrieves all issues for a project and processes them.
func (g *GitlabInstance) FetchProjectIssues(project *gitlab.Project) ([]*gitlab.Issue, error) {
	zap.L().Debug("Fetching issues for project", zap.String("project", project.PathWithNamespace))

	// Oldest first: issues are created sequentially in this order, so the
	// destination keeps the source chronology (GitLab defaults to newest first).
	fetchOpts := &gitlab.ListProjectIssuesOptions{
		OrderBy: new("created_at"),
		Sort:    new("asc"),
		ListOptions: gitlab.ListOptions{
			PerPage: issuesPerPage,
			Page:    1,
		},
	}

	issues := make([]*gitlab.Issue, 0)

	for {
		fetchedIssues, resp, err := g.Gitlab.Issues.ListProjectIssues(project.ID, fetchOpts)
		if err != nil {
			return nil, fmt.Errorf("failed to list issues for project %s: %w", project.PathWithNamespace, err)
		}

		issues = append(issues, fetchedIssues...)

		// GitLab omits the total page count above 10,000 results: follow the next page instead.
		if resp == nil || resp.NextPage == 0 {
			break
		}

		fetchOpts.Page = resp.NextPage
	}

	return issues, nil
}

// FetchProjectIssuesTitles retrieves all issue titles for a project and returns them as a map.
func (g *GitlabInstance) FetchProjectIssuesTitles(project *gitlab.Project) (map[string]struct{}, error) {
	// Fetch existing issues from the destination project
	issues, err := g.FetchProjectIssues(project)
	if err != nil {
		return nil, err
	}

	// Create a map of existing issue titles for quick lookup
	issueTitles := make(map[string]struct{})

	for _, issue := range issues {
		if issue != nil {
			issueTitles[issue.Title] = struct{}{}
		}
	}

	return issueTitles, nil
}

// ================
//	     POST
// ================

// MirrorIssue creates an issue in the destination project.
func (g *GitlabInstance) MirrorIssue(project *gitlab.Project, issue *gitlab.Issue) error {
	zap.L().Debug("Creating issue in destination project", zap.String("issue", issue.Title), zap.String(RoleDestination, project.HTTPURLToRepo))

	// Create the issue in the destination project
	created, _, err := g.Gitlab.Issues.CreateIssue(project.ID, &gitlab.CreateIssueOptions{
		Title:        &issue.Title,
		Description:  &issue.Description,
		Labels:       (*gitlab.LabelOptions)(&issue.Labels),
		CreatedAt:    issue.CreatedAt,
		Confidential: &issue.Confidential,
		DueDate:      issue.DueDate,
		Weight:       &issue.Weight,
		IssueType:    issue.IssueType,
	})

	if err == nil && issue.State == string(gitlab.ClosedEventType) {
		// If the issue is closed, close the issue just created in the destination project (by its
		// own IID: the destination does not number its issues like the source does).
		err = g.CloseIssue(project, created)
	}

	return err
}

// CloseIssue closes an issue of the destination project, given as the destination knows it.
func (g *GitlabInstance) CloseIssue(project *gitlab.Project, issue *gitlab.Issue) error {
	zap.L().Debug("Closing issue in destination project", zap.String("issue", issue.Title), zap.String(RoleDestination, project.HTTPURLToRepo))

	_, _, err := g.Gitlab.Issues.UpdateIssue(project.ID, issue.IID, &gitlab.UpdateIssueOptions{
		StateEvent: new(closeStateEvent),
	})
	if err != nil {
		return fmt.Errorf("failed to close issue %d in project %s: %w", issue.IID, project.PathWithNamespace, err)
	}

	return nil
}

// ================
//    CONTROLLER
// ================

// MirrorIssues mirrors issues from the source project to the destination project.
// It fetches existing issues from the destination project and creates new issues for those that do not.
func (g *GitlabInstance) MirrorIssues(sourceGitlab *GitlabInstance, sourceProject, destinationProject *gitlab.Project) {
	if entitiesInSync(telemetry.EntityIssue, sourceGitlab, g, sourceProject, destinationProject) {
		return
	}

	mirrorProjectEntities(
		telemetry.EntityIssue,
		sourceProject,
		destinationProject,
		g.FetchProjectIssuesTitles,
		sourceGitlab.FetchProjectIssues,
		func(issue *gitlab.Issue) string {
			return issue.Title
		},
		func(project *gitlab.Project, issue *gitlab.Issue) error {
			return g.MirrorIssue(project, issue)
		},
		createSequentially,
	)
}
