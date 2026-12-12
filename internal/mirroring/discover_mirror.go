package mirroring

import (
	"errors"
	"fmt"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
)

// addPullMirrorDetails completes the projects found by discover with their pull
// mirror settings, which the GraphQL API does not expose: whether the project is
// a pull mirror, of which URL, run by which user, and how. A destination needs
// them when it can hold pull mirrors (see IsPullMirrorAvailable), to tell the
// settings that already match from the ones to change.
//
// The projects of each mapped root group are listed through the REST API (one
// request per 100 projects); the projects outside of them are read one by one.
func (g *GitlabInstance) addPullMirrorDetails(found *discovery, roots []string) error {
	completed := make(map[string]struct{}, len(found.projects))

	for _, root := range roots {
		if _, exists := found.groups[root]; !exists {
			continue
		}

		err := g.addGroupPullMirrorDetails(root, found, completed)
		if err != nil {
			return err
		}
	}

	var (
		waitGroup sync.WaitGroup
		errs      []error
		errsMu    sync.Mutex
	)

	for path, project := range found.projects {
		if _, done := completed[path]; done {
			continue
		}

		waitGroup.Go(func() {
			details, _, err := g.Gitlab.Projects.GetProject(project.ID, &gitlab.GetProjectOptions{})
			if err != nil {
				errsMu.Lock()
				defer errsMu.Unlock()

				errs = append(errs, fmt.Errorf("failed to read the pull mirror settings of project %s: %w", path, err))

				return
			}

			copyPullMirrorDetails(project, details)
		})
	}

	waitGroup.Wait()

	return errors.Join(errs...)
}

// addGroupPullMirrorDetails completes the projects found under the group at
// fullPath, and records them in completed.
func (g *GitlabInstance) addGroupPullMirrorDetails(fullPath string, found *discovery, completed map[string]struct{}) error {
	opt := &gitlab.ListGroupProjectsOptions{
		Archived:         new(false),
		IncludeSubGroups: new(true),
		ListOptions:      gitlab.ListOptions{PerPage: projectsPerPage, Page: 1},
	}

	for {
		projects, resp, err := g.Gitlab.Groups.ListGroupProjects(fullPath, opt)
		if err != nil {
			return fmt.Errorf("failed to read the pull mirror settings of the projects of group %s: %w", fullPath, err)
		}

		for _, details := range projects {
			if project, ok := found.projects[details.PathWithNamespace]; ok {
				copyPullMirrorDetails(project, details)
				completed[details.PathWithNamespace] = struct{}{}
			}
		}

		if resp == nil || resp.NextPage == 0 {
			return nil
		}

		opt.Page = resp.NextPage
	}
}

// copyPullMirrorDetails copies the pull mirror settings of details to project.
func copyPullMirrorDetails(project, details *gitlab.Project) {
	project.Mirror = details.Mirror
	project.MirrorUserID = details.MirrorUserID
	project.MirrorTriggerBuilds = details.MirrorTriggerBuilds
	project.OnlyMirrorProtectedBranches = details.OnlyMirrorProtectedBranches
	project.MirrorOverwritesDivergedBranches = details.MirrorOverwritesDivergedBranches
	project.ImportURL = details.ImportURL
}

// groupForCreation returns sourceGroup with every attribute a group is created
// with. The GraphQL API does not tell the default branch name a group gives its
// new projects, so a group found through it is read again through the REST API,
// which only happens when the group is created on the destination. When that
// fails, the group is created without it.
func (g *GitlabInstance) groupForCreation(sourceGroup *gitlab.Group) *gitlab.Group {
	if !g.discovery.withGraphQL {
		return sourceGroup
	}

	// Without with_projects=false, GitLab lists the projects of the group along.
	//nolint:staticcheck // with_projects is deprecated but still served, and saves a listing
	group, _, err := g.Gitlab.Groups.GetGroup(sourceGroup.ID, &gitlab.GetGroupOptions{WithProjects: new(false)})
	if err != nil {
		zap.L().Warn("Could not read the default branch name of the source group, creating its copy without it", zap.String("group", sourceGroup.FullPath), zap.Error(err))

		return sourceGroup
	}

	return group
}
