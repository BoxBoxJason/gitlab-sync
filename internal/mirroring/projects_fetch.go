package mirroring

import (
	"path/filepath"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// storeProject stores the project in the Gitlab instance projects cache
// and updates the mirror mapping with the corresponding group creation options.
func (g *GitlabInstance) storeProject(project *gitlab.Project, parentGroupPath string, mirrorMapping *mirrorcfg.MirrorMapping) {
	// Add the project to the gitlab instance projects cache
	g.AddProject(project)

	if g.Role == RoleSource {
		// If the project is directly listed in the mirror mapping config,
		// its options are already set from the JSON; no group lookup needed.
		if _, ok := mirrorMapping.GetProject(project.PathWithNamespace); ok {
			return
		}

		zap.L().Debug("Storing project in mirror mapping", zap.String("project", project.HTTPURLToRepo), zap.String("group", parentGroupPath))
		// Retrieve the corresponding group creation options from the mirror mapping
		groupCreationOptions, ok := mirrorMapping.GetGroup(parentGroupPath)
		if !ok {
			zap.L().Error("Group not found in mirror mapping", zap.String("group", parentGroupPath))

			return
		}

		// Calculate the relative path between the project and the group
		relativePath, err := filepath.Rel(parentGroupPath, project.PathWithNamespace)
		if err != nil {
			zap.L().Error("Failed to calculate relative path for project", zap.String("project", project.HTTPURLToRepo), zap.String("group", parentGroupPath), zap.Error(err))

			return
		}

		// Add the project to the mirror mapping with the corresponding group creation options
		mirrorMapping.AddProject(project.PathWithNamespace, &mirrorcfg.MirroringOptions{
			DestinationPath:      filepath.Join(groupCreationOptions.DestinationPath, relativePath),
			CICDCatalog:          groupCreationOptions.CICDCatalog,
			MirrorIssues:         groupCreationOptions.MirrorIssues,
			MirrorTriggerBuilds:  groupCreationOptions.MirrorTriggerBuilds,
			Visibility:           groupCreationOptions.Visibility,
			MirrorReleases:       groupCreationOptions.MirrorReleases,
			MirrorReleaseAssets:  groupCreationOptions.MirrorReleaseAssets,
			ClaimOwnership:       groupCreationOptions.ClaimOwnership,
			PruneDestinationRefs: groupCreationOptions.PruneDestinationRefs,
		})
	}
}
