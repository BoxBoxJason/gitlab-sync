package mirroring

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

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

// storeDiscovery stores what discover found: every
// group and project under the closest mapped group it belongs to (see
// closestGroupFilter), the mapped projects under no group. On the source, the
// mapped groups and projects that were not found are reported.
func (g *GitlabInstance) storeDiscovery(found *discovery, projectFilters, groupFilters map[string]struct{}, mirrorMapping *mirrorcfg.MirrorMapping) {
	for _, path := range slices.Sorted(maps.Keys(found.groups)) {
		if filter, ok := closestGroupFilter(path, groupFilters); ok {
			g.StoreGroup(found.groups[path], filter, mirrorMapping)
		}
	}

	for _, path := range slices.Sorted(maps.Keys(found.projects)) {
		if _, mapped := projectFilters[path]; mapped {
			g.storeProject(found.projects[path], "", mirrorMapping)

			continue
		}

		if filter, ok := closestGroupFilter(path, groupFilters); ok {
			g.storeProject(found.projects[path], filter, mirrorMapping)
		}
	}

	g.reportMissing(found, projectFilters, groupFilters)

	zap.L().Debug("Found matching groups and projects through the GraphQL API", zap.String(RoleKey, g.Role), zap.Int("groups", g.GroupsLen()), zap.Int("projects", g.ProjectsLen()))
}

// StoreGroup stores the group in the instance cache. A source group the mirror
// mapping does not list is added to it, with the options of parentGroupPath.
func (g *GitlabInstance) StoreGroup(group *gitlab.Group, parentGroupPath string, mirrorMapping *mirrorcfg.MirrorMapping) {
	g.AddGroup(group)

	if _, mapped := mirrorMapping.GetGroup(group.FullPath); mapped || !g.IsSource() {
		return
	}

	if options := inheritedOptions(group.FullPath, parentGroupPath, mirrorMapping); options != nil {
		mirrorMapping.AddGroup(group.FullPath, options)
	}
}

// storeProject stores the project in the instance cache. A source project the
// mirror mapping does not list is added to it, with the options of parentGroupPath.
func (g *GitlabInstance) storeProject(project *gitlab.Project, parentGroupPath string, mirrorMapping *mirrorcfg.MirrorMapping) {
	g.AddProject(project)

	if _, mapped := mirrorMapping.GetProject(project.PathWithNamespace); mapped || !g.IsSource() {
		return
	}

	if options := inheritedOptions(project.PathWithNamespace, parentGroupPath, mirrorMapping); options != nil {
		mirrorMapping.AddProject(project.PathWithNamespace, options)
	}
}

// inheritedOptions returns the options the group or project at path takes from
// the mapped group at parentGroupPath, nil when that group is not mapped.
func inheritedOptions(path, parentGroupPath string, mirrorMapping *mirrorcfg.MirrorMapping) *mirrorcfg.MirroringOptions {
	zap.L().Debug("Storing in mirror mapping", zap.String("path", path), zap.String("group", parentGroupPath))

	parentOptions, ok := mirrorMapping.GetGroup(parentGroupPath)
	if !ok {
		zap.L().Error("Group not found in mirror mapping", zap.String("group", parentGroupPath))

		return nil
	}

	relativePath, err := filepath.Rel(parentGroupPath, path)
	if err != nil {
		zap.L().Error("Failed to calculate the path relative to the group", zap.String("path", path), zap.String("group", parentGroupPath), zap.Error(err))

		return nil
	}

	return parentOptions.Below(relativePath)
}

// reportMissing reports the mapped groups and projects the source does not
// have. On the destination, they are the ones the mirroring creates.
func (g *GitlabInstance) reportMissing(found *discovery, projectFilters, groupFilters map[string]struct{}) {
	for _, path := range slices.Sorted(maps.Keys(groupFilters)) {
		if _, ok := found.groups[path]; !ok {
			g.reportNotFound("group", path)
		}
	}

	for _, path := range slices.Sorted(maps.Keys(projectFilters)) {
		if _, ok := found.projects[path]; !ok {
			g.reportNotFound("project", path)
		}
	}
}

func (g *GitlabInstance) reportNotFound(kind, path string) {
	if g.IsSource() {
		helpers.Report(fmt.Errorf("failed to retrieve %s %s: it does not exist on the source instance, or the source token cannot read it", kind, path))

		return
	}

	zap.L().Debug("Does not exist yet", zap.String(kind, path), zap.String(RoleKey, g.Role))
}

// rootGroupFilters returns the group filters that are not nested in another one,
// sorted: discovering them finds the nested ones too.
//
//proof:paths/root-filters-cover
func rootGroupFilters(groupFilters map[string]struct{}) []string {
	var roots []string

	for path := range groupFilters {
		if _, nested := closestGroupFilter(parentPath(path), groupFilters); !nested {
			roots = append(roots, path)
		}
	}

	slices.Sort(roots)

	return roots
}

// closestGroupFilter returns the group filter path is, or else the deepest one
// path is nested in.
//
//proof:paths/closest-group-filter
func closestGroupFilter(path string, groupFilters map[string]struct{}) (string, bool) {
	for current := path; current != ""; current = parentPath(current) {
		if _, ok := groupFilters[current]; ok {
			return current, true
		}
	}

	return "", false
}

// parentPath returns the path of the namespace holding path, empty for a top
// level one.
func parentPath(path string) string {
	slash := strings.LastIndex(path, "/")
	if slash < 0 {
		return ""
	}

	return path[:slash]
}
