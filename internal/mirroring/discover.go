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
	// entityKeys are the prefetched issue titles and release tags of the
	// projects (see prefetchEntityKeys).
	entityKeys entityKeys
	// withGraphQL is set when the groups and projects were found by the GraphQL
	// discovery (see discover) rather than the REST listings.
	withGraphQL bool
	// pullMirrorDetails is set on a destination whose projects may carry pull
	// mirror settings, which the GraphQL API does not expose (see
	// addPullMirrorDetails).
	pullMirrorDetails bool
}

// FetchAll retrieves the projects and groups of the GitLab instance that match
// the filters and stores them in the instance cache.
//
// The GraphQL API is asked first, for the mapped groups and projects only (see
// discover). When it fails (an older GitLab, a GraphQL API turned off, ...),
// the REST listings take over, as --source-big and --destination-big tune them.
//
// Failures are logged as they happen (via helpers.Report).
func (g *GitlabInstance) FetchAll(projectFilters, groupFilters map[string]struct{}, mirrorMapping *mirrorcfg.MirrorMapping) {
	zap.L().Info("Fetching all projects and groups from GitLab instance", zap.String(RoleKey, g.Role), zap.String(InstanceSizeKey, g.InstanceSize), zap.Int("projects", len(projectFilters)), zap.Int("groups", len(groupFilters)))

	if g.fetchWithGraphQL(projectFilters, groupFilters, mirrorMapping) {
		return
	}

	waitGroup := sync.WaitGroup{}
	waitGroup.Add(fetchWorkerCount)

	go func() {
		defer waitGroup.Done()

		g.FetchAndProcessGroups(groupFilters, mirrorMapping)
	}()
	go func() {
		defer waitGroup.Done()

		g.FetchAndProcessProjects(projectFilters, groupFilters, mirrorMapping)
	}()

	waitGroup.Wait()
}

// fetchWithGraphQL runs the GraphQL discovery and stores what it found. It
// stores nothing and returns false when the discovery failed.
func (g *GitlabInstance) fetchWithGraphQL(projectFilters, groupFilters map[string]struct{}, mirrorMapping *mirrorcfg.MirrorMapping) bool {
	found, err := g.discover(projectFilters, groupFilters)
	if err == nil && g.discovery.pullMirrorDetails {
		err = g.addPullMirrorDetails(found, rootGroupFilters(groupFilters))
	}

	if err != nil {
		zap.L().Warn("Could not find the groups and projects through the GraphQL API, listing them through the REST API instead", zap.String(RoleKey, g.Role), zap.Error(err))

		return false
	}

	g.discovery.withGraphQL = true
	g.storeDiscovery(found, projectFilters, groupFilters, mirrorMapping)

	return true
}

// discovery holds the groups and projects a GraphQL discovery found, by full path.
type discovery struct {
	groups   map[string]*gitlab.Group
	projects map[string]*gitlab.Project
	mu       sync.Mutex
}

func (d *discovery) addGroup(group *gitlab.Group) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.groups[group.FullPath] = group
}

func (d *discovery) addProject(project *gitlab.Project) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.projects[project.PathWithNamespace] = project
}

// discover finds through the GraphQL API the groups and projects the filters
// select: every mapped group with its descendant groups and the projects they
// hold (one query per page of 100), and every mapped project (one query per 50).
// Instead of listing every project and group of the instance, a run only reads
// what its mapping is about.
//
// Like the REST listings, it leaves out the archived projects and the ones
// scheduled for deletion (but see discoverProjects). A mapped group nested in
// another mapped group is found through its ancestor.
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
	variables := map[string]any{"fullPath": fullPath, "projects": true, "groups": true}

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
const projectsDiscoveryQuery = `query($fullPaths: [String!], $archived: ProjectArchived, $notAimedForDeletion: Boolean) {
  projects(fullPaths: $fullPaths, first: 50, archived: $archived, notAimedForDeletion: $notAimedForDeletion) {
    nodes { ...projectFields }
  }
}
` + graphQLProjectFields

type projectsDiscoveryData struct {
	Projects graphQLProjectPage `json:"projects"`
}

// discoverProjects reads the projects at fullPaths (at most graphQLPathsPerQuery)
// into found. The projects that do not exist are left out. So are the archived
// ones and the ones scheduled for deletion, as the REST listing of a small
// instance leaves them out; a big instance reads them, as GetProject does.
func (g *GitlabInstance) discoverProjects(fullPaths []string, found *discovery) error {
	variables := map[string]any{"fullPaths": fullPaths, "archived": "EXCLUDE", "notAimedForDeletion": true}
	if g.IsBig() {
		variables["archived"], variables["notAimedForDeletion"] = "INCLUDE", false
	}

	data, err := graphQLQuery[projectsDiscoveryData](g, projectsDiscoveryQuery, variables)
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
