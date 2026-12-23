package mirroring

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// graphQLPathsPerQuery is the most project paths GitLab accepts in one
// projects(fullPaths:) query.
const graphQLPathsPerQuery = 50

// discoveryState tells how the groups and projects of an instance were found.
type discoveryState struct {
	// owned are the destination groups and projects the user directly owns
	// (see prefetchGroupOwnership and prefetchProjects).
	owned owned
	// entityKeys are the prefetched issue titles and release tags of the
	// projects (see prefetchProjects).
	entityKeys entityKeys
	// pullMirrorDetails is set on a destination whose projects may carry pull
	// mirror settings, which the GraphQL API does not expose (see
	// addPullMirrorDetails).
	pullMirrorDetails bool
}

// FetchAll finds the groups and projects of the GitLab instance that match the
// filters (see discover) and stores them in the instance cache. It stores
// nothing when it fails.
func (g *GitlabInstance) FetchAll(projectFilters, groupFilters map[string]struct{}, mirrorMapping *mirrorcfg.MirrorMapping) error {
	zap.L().Info("Fetching the mapped projects and groups from GitLab instance", zap.String(RoleKey, g.Role), zap.Int("projects", len(projectFilters)), zap.Int("groups", len(groupFilters)))

	found, err := g.discover(projectFilters, groupFilters)
	if err == nil && g.discovery.pullMirrorDetails {
		err = g.addPullMirrorDetails(found, rootGroupFilters(groupFilters))
	}

	if err != nil {
		return fmt.Errorf("failed to find the groups and projects of the %s GitLab instance: %w", g.Role, err)
	}

	g.storeDiscovery(found, projectFilters, groupFilters, mirrorMapping)

	return nil
}

// discover finds through the GraphQL API the groups and projects the filters
// select: every mapped group with its descendant groups and the projects they
// hold (one query per page of 100), and every mapped project (one query per 50).
// Instead of listing every project and group of the instance, a run only reads
// what its mapping is about.
//
// It leaves out the archived projects and the ones scheduled for deletion. A
// mapped group nested in another mapped group is found through its ancestor.
func (g *GitlabInstance) discover(projectFilters, groupFilters map[string]struct{}) (*discovery, error) {
	found := &discovery{groups: make(map[string]*gitlab.Group), projects: make(map[string]*gitlab.Project)}

	var (
		waitGroup sync.WaitGroup
		errs      []error
		errsMu    sync.Mutex
	)

	run := func(task func() error) {
		waitGroup.Go(func() {
			err := task()
			if err != nil {
				errsMu.Lock()
				defer errsMu.Unlock()

				errs = append(errs, err)
			}
		})
	}

	for _, root := range rootGroupFilters(groupFilters) {
		run(func() error { return g.discoverGroup(root, found) })
	}

	for chunk := range slices.Chunk(slices.Sorted(maps.Keys(projectFilters)), graphQLPathsPerQuery) {
		run(func() error { return g.discoverProjects(chunk, found) })
	}

	waitGroup.Wait()

	err := errors.Join(errs...)
	if err != nil {
		return nil, err
	}

	return found, nil
}

// groupDiscoveryQuery reads a group, its descendant groups and the projects it
// holds, its subgroups included. The connections that have no page left are
// skipped through the $projects and $groups variables.
const groupDiscoveryQuery = `query($fullPath: ID!, $projectsAfter: String, $groupsAfter: String, $projects: Boolean!, $groups: Boolean!) {
  group(fullPath: $fullPath) { ...groupFields }
  pages: group(fullPath: $fullPath) {
    projects(includeSubgroups: true, includeArchived: false, notAimedForDeletion: true, first: 100, after: $projectsAfter) @include(if: $projects) {
      pageInfo { hasNextPage endCursor }
      nodes { ...projectFields }
    }
    descendantGroups(includeParentDescendants: true, first: 100, after: $groupsAfter) @include(if: $groups) {
      pageInfo { hasNextPage endCursor }
      nodes { ...groupFields }
    }
  }
}
` + graphQLGroupFields + "\n" + graphQLProjectFields

type groupDiscoveryData struct {
	Group *graphQLGroup         `json:"group"`
	Pages *discoveredGroupPages `json:"pages"`
}

// discoveredGroupPages is a page of the projects and descendant groups of a
// group. A connection with no page left is not read, and nil.
type discoveredGroupPages struct {
	Projects         *graphQLProjectPage `json:"projects"`
	DescendantGroups *graphQLGroupPage   `json:"descendantGroups"`
}

type graphQLProjectPage struct {
	Nodes    []graphQLProject `json:"nodes"`
	PageInfo graphQLPageInfo  `json:"pageInfo"`
}

type graphQLGroupPage struct {
	Nodes    []graphQLGroup  `json:"nodes"`
	PageInfo graphQLPageInfo `json:"pageInfo"`
}

// discoverGroup reads the group at fullPath with its descendant groups and
// projects into found. A group that does not exist is left out.
func (g *GitlabInstance) discoverGroup(fullPath string, found *discovery) error {
	variables := map[string]any{"fullPath": fullPath, projectsSegment: true, "groups": true}

	for first := true; ; first = false {
		data, err := graphQLQuery[groupDiscoveryData](g, groupDiscoveryQuery, variables)
		if err != nil {
			return fmt.Errorf("failed to read group %s: %w", fullPath, err)
		}

		if data.Group == nil || data.Pages == nil {
			if first {
				return nil
			}

			// Gone between two pages (deleted, moved, ...): what was read is partial.
			return fmt.Errorf("%w: group %s could no longer be read while its pages were", errGraphQL, fullPath)
		}

		if first {
			err = addConverted(found.addGroup, data.Group, (*graphQLGroup).restGroup)
			if err != nil {
				return err
			}
		}

		morePages, err := addGroupPage(data, found, variables)
		if err != nil || !morePages {
			return err
		}
	}
}

// addGroupPage adds a page of the projects and descendant groups of a group to
// found, and sets the variables reading the next page. It returns whether there
// is one.
func addGroupPage(data groupDiscoveryData, found *discovery, variables map[string]any) (bool, error) {
	morePages := false

	if projects := data.Pages.Projects; projects != nil {
		for i := range projects.Nodes {
			err := addConverted(found.addProject, &projects.Nodes[i], (*graphQLProject).restProject)
			if err != nil {
				return false, err
			}
		}

		variables["projects"], variables["projectsAfter"] = projects.PageInfo.HasNextPage, projects.PageInfo.EndCursor
		morePages = projects.PageInfo.HasNextPage
	}

	if groups := data.Pages.DescendantGroups; groups != nil {
		for i := range groups.Nodes {
			err := addConverted(found.addGroup, &groups.Nodes[i], (*graphQLGroup).restGroup)
			if err != nil {
				return false, err
			}
		}

		variables["groups"], variables["groupsAfter"] = groups.PageInfo.HasNextPage, groups.PageInfo.EndCursor
		morePages = morePages || groups.PageInfo.HasNextPage
	}

	return morePages, nil
}

// projectsDiscoveryQuery reads projects by full path (see discoverProjects).
const projectsDiscoveryQuery = `query($fullPaths: [String!]) {
  projects(fullPaths: $fullPaths, first: 50, archived: EXCLUDE, notAimedForDeletion: true) {
    nodes { ...projectFields }
  }
}
` + graphQLProjectFields

type projectsDiscoveryData struct {
	Projects graphQLProjectPage `json:"projects"`
}

// discoverProjects reads the projects at fullPaths (at most graphQLPathsPerQuery)
// into found. The projects that do not exist, are archived or are scheduled for
// deletion are left out.
func (g *GitlabInstance) discoverProjects(fullPaths []string, found *discovery) error {
	data, err := graphQLQuery[projectsDiscoveryData](g, projectsDiscoveryQuery, map[string]any{"fullPaths": fullPaths})
	if err != nil {
		return fmt.Errorf("failed to read projects %s: %w", strings.Join(fullPaths, ", "), err)
	}

	for i := range data.Projects.Nodes {
		err = addConverted(found.addProject, &data.Projects.Nodes[i], (*graphQLProject).restProject)
		if err != nil {
			return err
		}
	}

	return nil
}
