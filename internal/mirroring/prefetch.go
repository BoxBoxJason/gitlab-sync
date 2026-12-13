package mirroring

import (
	"fmt"
	"slices"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// entityKeys holds, by project path, the keys of the issues (their titles) and
// of the releases (their tags) of the projects, as prefetchProjects read them.
// A project is missing when its keys are unknown: it was not prefetched, or it
// has more than a page of them. issueStates holds the titles of its issues by state.
type entityKeys struct {
	issues      map[string][]string
	releases    map[string][]string
	issueStates map[issueState][]string
	mu          sync.RWMutex
}

// prefetchProjects reads through the GraphQL API, 50 projects per query:
//
//   - the issue titles and release tags of the mapped projects that mirror their
//     issues or releases (without their assets, which are kept in sync through
//     the REST API), on both sides. A project whose destination already holds
//     every source key has nothing to mirror, and skips the listings instead of
//     two per project and kind (see entitiesInSync);
//   - the direct owners of the destination projects claim_ownership applies to,
//     whose ownership is then only written when the user does not hold it (see
//     ClaimOwnershipToProject).
//
// A failure only costs the shortcut: the projects are mirrored as without it.
func prefetchProjects(source, destination *GitlabInstance, mirrorMapping *mirrorcfg.MirrorMapping) {
	var sourcePaths, destinationPaths, ownersPaths []string

	for sourcePath, options := range mirrorMapping.ProjectsSnapshot() {
		if destination.GetProject(options.DestinationPath) == nil {
			continue
		}

		releases := helpers.Deref(options.MirrorReleases, false) && !helpers.Deref(options.MirrorReleaseAssets, false)
		// The destination keys of a project are only of use next to the source ones.
		entities := (helpers.Deref(options.MirrorIssues, false) || releases) && source.GetProject(sourcePath) != nil
		if entities {
			sourcePaths = append(sourcePaths, sourcePath)
		}

		if entities {
			destinationPaths = append(destinationPaths, options.DestinationPath)
		} else if helpers.Deref(options.ClaimOwnership, false) {
			// Only the owners are of use: no page of issues and releases.
			ownersPaths = append(ownersPaths, options.DestinationPath)
		}
	}

	var waitGroup sync.WaitGroup

	waitGroup.Go(func() { source.prefetchProjectDetails(sourcePaths, entityKeysQuery) })
	waitGroup.Go(func() { destination.prefetchProjectDetails(destinationPaths, projectDetailsQuery) })
	waitGroup.Go(func() { destination.prefetchProjectDetails(ownersPaths, ownersQuery) })
	waitGroup.Wait()
}

// entityKeysFields selects the issue titles and release tags of a project, a
// page of each.
const entityKeysFields = `fullPath
      issues(first: 100) { pageInfo { hasNextPage } nodes { title state } }
      releases(first: 100) { pageInfo { hasNextPage } nodes { tagName } }`

// entityKeysQuery reads the issue titles and release tags of projects.
const entityKeysQuery = `query($fullPaths: [String!]) {
  projects(fullPaths: $fullPaths, first: 50) {
    nodes {
      ` + entityKeysFields + `
    }
  }
}`

// projectDetailsQuery reads, along with what entityKeysQuery does, the direct
// owners of projects. It is a query of its own rather than an @include of the
// owners in entityKeysQuery: GitLab validates the fields an @include leaves out
// too, so an instance that rejects them would lose the entity keys as well.
const projectDetailsQuery = `query($fullPaths: [String!]) {
  projects(fullPaths: $fullPaths, first: 50) {
    nodes {
      ` + entityKeysFields + `
      ` + ownersField + `
    }
  }
}`

// ownersField selects the direct owners of a project.
const ownersField = `members: projectMembers(relations: [DIRECT], accessLevels: [OWNER], first: 100) {
        pageInfo { hasNextPage } nodes { user { id } }
      }`

// ownersQuery reads the direct owners of projects, without their entity keys.
const ownersQuery = `query($fullPaths: [String!]) {
  projects(fullPaths: $fullPaths, first: 50) {
    nodes {
      fullPath
      ` + ownersField + `
    }
  }
}`

type entityKeysData struct {
	Projects entityKeysPage `json:"projects"`
}

type entityKeysPage struct {
	Nodes []projectEntityKeys `json:"nodes"`
}

// projectEntityKeys is a page of the issue titles, release tags and direct
// owners of a project. A field is nil when it was not asked for.
type projectEntityKeys struct {
	Members  *membersPage     `json:"members"`
	Issues   *issueTitlesPage `json:"issues"`
	Releases *releaseTagsPage `json:"releases"`
	FullPath string           `json:"fullPath"`
}

type issueTitlesPage struct {
	Nodes    []issueTitle    `json:"nodes"`
	PageInfo graphQLPageInfo `json:"pageInfo"`
}

type issueTitle struct {
	Title string `json:"title"`
	State string `json:"state"`
}

type releaseTagsPage struct {
	Nodes    []releaseTag    `json:"nodes"`
	PageInfo graphQLPageInfo `json:"pageInfo"`
}

type releaseTag struct {
	TagName string `json:"tagName"`
}

// prefetchProjectDetails reads with query the issue titles and release tags of
// the projects at paths (entityKeysQuery), whether the user directly owns them
// (ownersQuery), or both (projectDetailsQuery).
func (g *GitlabInstance) prefetchProjectDetails(paths []string, query string) {
	slices.Sort(paths)

	for chunk := range slices.Chunk(paths, graphQLPathsPerQuery) {
		variables := map[string]any{"fullPaths": chunk}

		data, err := graphQLQuery[entityKeysData](g, query, variables)
		if err != nil && query == projectDetailsQuery {
			// The owners alone may be what the instance cannot answer: keep the
			// entity keys, and claim the ownership as without the shortcut.
			zap.L().Debug("Could not prefetch the owners of projects, writing their ownership", zap.String(RoleKey, g.Role), zap.Error(err))

			query = entityKeysQuery
			data, err = graphQLQuery[entityKeysData](g, query, variables)
		}

		if err != nil {
			zap.L().Debug("Could not prefetch the details of projects, reading them one project at a time", zap.String(RoleKey, g.Role), zap.Error(err))

			return
		}

		g.storeProjectDetails(data.Projects.Nodes)
	}
}

// storeProjectDetails stores what prefetchProjectDetails read: the issue titles
// and release tags of the projects that hold a single page of them, and the
// projects the user directly owns. A project whose issues and releases were not
// read (Issues and Releases are nil) is not known as holding none.
func (g *GitlabInstance) storeProjectDetails(projects []projectEntityKeys) {
	issues, releases := make(map[string][]string), make(map[string][]string)
	states := make(map[issueState][]string)

	for _, project := range projects {
		if project.Members != nil && g.ownedBy(project.Members) {
			g.discovery.owned.add(ownedProject, project.FullPath)
		}

		if project.Issues != nil && !project.Issues.PageInfo.HasNextPage {
			issues[project.FullPath] = make([]string, 0, len(project.Issues.Nodes))
			for _, issue := range project.Issues.Nodes {
				issues[project.FullPath] = append(issues[project.FullPath], issue.Title)
				state := issueState{project.FullPath, issue.State == string(gitlab.ClosedEventType)}
				states[state] = append(states[state], issue.Title)
			}
		}

		if project.Releases != nil && !project.Releases.PageInfo.HasNextPage {
			releases[project.FullPath] = make([]string, 0, len(project.Releases.Nodes))
			for _, release := range project.Releases.Nodes {
				releases[project.FullPath] = append(releases[project.FullPath], release.TagName)
			}
		}
	}

	g.discovery.entityKeys.set(issues, releases)
	g.discovery.entityKeys.setStates(states)
}

// entitiesInSync tells, from the prefetched keys, whether the destination
// project already holds every issue or release (entityName) of the source
// project, and no open issue with the title of a closed source one. If so, it records them as skipped, as mirrorProjectEntities does.
//
//proof:entities/prefetch-shortcut
func entitiesInSync(entityName string, source, destination *GitlabInstance, sourceProject, destinationProject *gitlab.Project) bool {
	sourceKeys, known := source.discovery.entityKeys.get(entityName, sourceProject.PathWithNamespace)
	if !known {
		return false
	}

	destinationKeys, known := destination.discovery.entityKeys.get(entityName, destinationProject.PathWithNamespace)
	if !known {
		return false
	}

	held := make(map[string]struct{}, len(destinationKeys))
	for _, key := range destinationKeys {
		held[key] = struct{}{}
	}

	for _, key := range sourceKeys {
		if _, ok := held[key]; !ok {
			return false
		}
	}

	if entityName == telemetry.EntityIssue {
		open := destination.discovery.entityKeys.titles(destinationProject.PathWithNamespace, false)
		closed := source.discovery.entityKeys.titles(sourceProject.PathWithNamespace, true)

		if slices.ContainsFunc(closed, func(title string) bool { return slices.Contains(open, title) }) {
			return false
		}
	}

	zap.L().Debug(fmt.Sprintf("Every %s of the source project is already on the destination project", entityName), zap.String(RoleSource, sourceProject.HTTPURLToRepo), zap.String(RoleDestination, destinationProject.HTTPURLToRepo))

	for range sourceKeys {
		telemetry.RecordEntity(entityName, telemetry.OperationSkip, telemetry.OutcomeSuccess)
	}

	return true
}
