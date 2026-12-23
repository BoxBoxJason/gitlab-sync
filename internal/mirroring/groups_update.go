package mirroring

import (
	"errors"
	"fmt"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// updateGroupFromSource updates the destination group with settings from the source group.
// It copies the group avatar and updates the group attributes.
//
// It returns false when the attributes or avatar sync failed.
func (g *GitlabInstance) updateGroupFromSource(sourceGitlabInstance *GitlabInstance, sourceGroup, destinationGroup *gitlab.Group, copyOptions *mirrorcfg.MirroringOptions) bool {
	// Immediately capture pointers in local variables to avoid any late overrides
	srcGroup := sourceGroup
	dstGroup := destinationGroup
	cpOpts := copyOptions

	if srcGroup == nil || dstGroup == nil {
		helpers.Report(errors.New("source or destination group is nil"))

		return false
	}

	var failures taskFailures

	waitGroup := sync.WaitGroup{}
	waitGroup.Add(groupUpdateTasks)

	go func(sg, dg *gitlab.Group, cp *mirrorcfg.MirroringOptions) {
		defer waitGroup.Done()

		failures.Report(g.syncGroupAttributes(sg, dg, cp))
	}(srcGroup, dstGroup, cpOpts)

	go func(sg, dg *gitlab.Group) {
		defer waitGroup.Done()

		failures.Report(sourceGitlabInstance.copyGroupAvatar(g, dg, sg))
	}(srcGroup, dstGroup)

	waitGroup.Wait()

	return !failures.Failed()
}

// syncGroupAttributes updates the destination group with settings from the source group.
// It checks if any diverged group data exists and if so, it overwrites it.
func (g *GitlabInstance) syncGroupAttributes(sourceGroup, destinationGroup *gitlab.Group, copyOptions *mirrorcfg.MirroringOptions) error {
	zap.L().Debug("Checking if group requires attributes resync", zap.String(RoleSource, sourceGroup.FullPath), zap.String(RoleDestination, destinationGroup.FullPath))

	gitlabEditOptions := &gitlab.UpdateGroupOptions{}
	missmatched := false

	if sourceGroup.Name != destinationGroup.Name {
		gitlabEditOptions.Name = &sourceGroup.Name
		missmatched = true
	}

	if sourceGroup.Description != destinationGroup.Description {
		gitlabEditOptions.Description = &sourceGroup.Description
		missmatched = true
	}

	// Without the option, the group keeps the visibility it was created with.
	if copyOptions.Visibility != nil && *copyOptions.Visibility != string(destinationGroup.Visibility) {
		visibilityValue := mirrorcfg.ConvertVisibility(copyOptions.Visibility)
		gitlabEditOptions.Visibility = &visibilityValue
		missmatched = true
	}

	if missmatched {
		updatedGroup, _, err := g.Gitlab.Groups.UpdateGroup(destinationGroup.ID, gitlabEditOptions)
		if err != nil {
			return fmt.Errorf("failed to edit group %s: %w", destinationGroup.FullPath, err)
		}

		destinationGroup = updatedGroup

		zap.L().Debug("Group attributes resync completed", zap.String(RoleSource, sourceGroup.FullPath), zap.String(RoleDestination, destinationGroup.FullPath))
	} else {
		zap.L().Debug("Group attributes are already in sync, skipping", zap.String(RoleSource, sourceGroup.FullPath), zap.String(RoleDestination, destinationGroup.FullPath))
	}

	return nil
}
