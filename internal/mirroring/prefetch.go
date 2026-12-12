package mirroring

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// entityKeys holds, by project path, the keys of the issues (their titles) and
// of the releases (their tags) of the projects, as prefetchEntityKeys read them.
// A project is missing when its keys are unknown: it was not prefetched, or it
// has more than a page of them.
type entityKeys struct {
	issues   map[string][]string
	releases map[string][]string
	mu       sync.RWMutex
}

func (k *entityKeys) get(entityName, path string) ([]string, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()

	byPath := k.issues
	if entityName == telemetry.EntityRelease {
		byPath = k.releases
	}

	keys, ok := byPath[path]

	return keys, ok
}

func (k *entityKeys) set(issues, releases map[string][]string) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if k.issues == nil {
		k.issues, k.releases = make(map[string][]string), make(map[string][]string)
	}

	maps.Copy(k.issues, issues)
	maps.Copy(k.releases, releases)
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
	var sourcePaths, destinationPaths []string

	for sourcePath, options := range mirrorMapping.ProjectsSnapshot() {
		if destination.GetProject(options.DestinationPath) == nil {
			continue
		}

		releases := helpers.Deref(options.MirrorReleases, false) && !helpers.Deref(options.MirrorReleaseAssets, false)
		entities := helpers.Deref(options.MirrorIssues, false) || releases

		if entities && source.GetProject(sourcePath) != nil {
			sourcePaths = append(sourcePaths, sourcePath)
		}

		if entities || helpers.Deref(options.ClaimOwnership, false) {
			destinationPaths = append(destinationPaths, options.DestinationPath)
		}
	}

	var waitGroup sync.WaitGroup

	waitGroup.Go(func() { source.prefetchProjectDetails(sourcePaths, false) })
	waitGroup.Go(func() { destination.prefetchProjectDetails(destinationPaths, true) })
	waitGroup.Wait()
}

// projectDetailsQuery reads the issue titles and release tags of projects, a
// page of each, and with $owners their direct owners.
const projectDetailsQuery = `query($fullPaths: [String!], $owners: Boolean!) {
  projects(fullPaths: $fullPaths, first: 50) {
    nodes {
      fullPath
      issues(first: 100) { pageInfo { hasNextPage } nodes { title } }
      releases(first: 100) { pageInfo { hasNextPage } nodes { tagName } }
      members: projectMembers(relations: [DIRECT], accessLevels: [OWNER], first: 100) @include(if: $owners) {
        pageInfo { hasNextPage } nodes { user { id } }
      }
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
// owners of a project. Members is nil when the owners were not asked for.
type projectEntityKeys struct {
	Members  *membersPage    `json:"members"`
	FullPath string          `json:"fullPath"`
	Issues   issueTitlesPage `json:"issues"`
	Releases releaseTagsPage `json:"releases"`
}

type issueTitlesPage struct {
	Nodes    []issueTitle    `json:"nodes"`
	PageInfo graphQLPageInfo `json:"pageInfo"`
}

type issueTitle struct {
	Title string `json:"title"`
}

type releaseTagsPage struct {
	Nodes    []releaseTag    `json:"nodes"`
	PageInfo graphQLPageInfo `json:"pageInfo"`
}

type releaseTag struct {
	TagName string `json:"tagName"`
}

// prefetchProjectDetails reads the issue titles and release tags of the
// projects at paths and, with owners, whether the user directly owns them.
func (g *GitlabInstance) prefetchProjectDetails(paths []string, owners bool) {
	slices.Sort(paths)

	for chunk := range slices.Chunk(paths, graphQLPathsPerQuery) {
		data, err := graphQLQuery[entityKeysData](g, projectDetailsQuery, map[string]any{"fullPaths": chunk, "owners": owners})
		if err != nil {
			zap.L().Debug("Could not prefetch the issues, releases and owners of projects, reading them one project at a time", zap.String(RoleKey, g.Role), zap.Error(err))

			return
		}

		issues, releases := make(map[string][]string), make(map[string][]string)

		for _, project := range data.Projects.Nodes {
			if project.Members != nil && g.ownedBy(project.Members) {
				g.discovery.owned.add(ownedProject, project.FullPath)
			}

			if !project.Issues.PageInfo.HasNextPage {
				issues[project.FullPath] = make([]string, 0, len(project.Issues.Nodes))
				for _, issue := range project.Issues.Nodes {
					issues[project.FullPath] = append(issues[project.FullPath], issue.Title)
				}
			}

			if !project.Releases.PageInfo.HasNextPage {
				releases[project.FullPath] = make([]string, 0, len(project.Releases.Nodes))
				for _, release := range project.Releases.Nodes {
					releases[project.FullPath] = append(releases[project.FullPath], release.TagName)
				}
			}
		}

		g.discovery.entityKeys.set(issues, releases)
	}
}

// entitiesInSync tells, from the prefetched keys, whether the destination
// project already holds every issue or release (entityName) of the source
// project. If so, it records them as skipped, as mirrorProjectEntities does.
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

	zap.L().Debug(fmt.Sprintf("Every %s of the source project is already on the destination project", entityName), zap.String(RoleSource, sourceProject.HTTPURLToRepo), zap.String(RoleDestination, destinationProject.HTTPURLToRepo))

	for range sourceKeys {
		telemetry.RecordEntity(entityName, telemetry.OperationSkip, telemetry.OutcomeSuccess)
	}

	return true
}
