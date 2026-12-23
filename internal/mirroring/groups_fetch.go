package mirroring

import (
	"path/filepath"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// StoreGroup stores the group in the Gitlab instance groups cache
// and updates the mirror mapping with the corresponding group creation options.
func (g *GitlabInstance) StoreGroup(group *gitlab.Group, parentGroupPath string, mirrorMapping *mirrorcfg.MirrorMapping) {
	if group == nil {
		zap.L().Error("Failed to store group in mirror mapping: nil group")

		return
	}

	// Add the group to the gitlab instance groups cache
	g.AddGroup(group)

	if g.Role == RoleSource {
		zap.L().Debug("Storing group in mirror mapping", zap.String("group", group.FullPath), zap.String("parentGroup", parentGroupPath))
		// A group listed in the mirror mapping keeps the options it was given there.
		if _, ok := mirrorMapping.GetGroup(group.FullPath); ok {
			return
		}

		// Retrieve the corresponding group creation options from the mirror mapping
		groupCreationOptions, ok := mirrorMapping.GetGroup(parentGroupPath)
		if !ok {
			zap.L().Error("Group not found in mirror mapping", zap.String("group", parentGroupPath))

			return
		}

		// Calculate the relative path between the group and the parent group
		relativePath, err := filepath.Rel(parentGroupPath, group.FullPath)
		if err != nil {
			zap.L().Error("Failed to calculate relative path for group", zap.String("group", group.FullPath), zap.String("parentGroup", parentGroupPath), zap.Error(err))

			return
		}

		// Add the group to the mirror mapping
		mirrorMapping.AddGroup(group.FullPath, &mirrorcfg.MirroringOptions{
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
