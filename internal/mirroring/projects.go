package mirroring

import (
	"fmt"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
)

const (
	projectsPerPage        = 100
	updateProjectBaseTasks = 3
)

// MirrorProjectGit mirrors the git content of the source project, by pull mirroring when available or by pushing otherwise.
func (g *GitlabInstance) MirrorProjectGit(sourceGitlabInstance *GitlabInstance, sourceProject, destinationProject *gitlab.Project, mirrorOptions *mirrorcfg.MirroringOptions) error {
	if g.PullMirrorAvailable {
		return g.EnableProjectMirrorPull(sourceProject, destinationProject, mirrorOptions)
	}

	// The import status of a pull mirror tracks its mirror updates, not an
	// import: such a project must still have its pull mirror turned off.
	if g.importingRepository(destinationProject) {
		helpers.ReportNonBlocking(fmt.Errorf("the destination is still importing the repository of %s, a later run mirrors it once the import is over", destinationProject.PathWithNamespace))

		return nil
	}

	err := g.DisableProjectMirrorPull(destinationProject)
	if err != nil {
		return err
	}

	// The slots are taken inside MirrorRepo, once the cache entry is locked, so a
	// repository waiting on another mirroring of the same source holds no slot.
	slots := &helpers.MirrorSlots{Transfer: g.acquireGitSlot, Probe: g.acquireProbeSlot}

	pushOptions := mirrorPushOptions(mirrorOptions)
	if g.protections != nil {
		pushOptions.Gate = &branchGate{destination: g, project: destinationProject}
	}

	err = helpers.MirrorRepo(g.GitCache, sourceProject.HTTPURLToRepo, destinationProject.HTTPURLToRepo, sourceGitlabInstance.GitAuth, g.GitAuth, pushOptions, slots)
	if err != nil {
		return fmt.Errorf("failed to mirror repository from %s to %s: %w", sourceProject.PathWithNamespace, destinationProject.PathWithNamespace, err)
	}

	return nil
}

// mirrorPushOptions returns how the git push of a freemium mirroring run is made.
//
// Like a pull mirror with mirror_trigger_builds off, the push must not run CI on
// the destination for the branches and tags it updates, unless the option is
// explicitly enabled. Missing options count as disabled.
//
// The destination branches and tags the source does not hold are deleted unless
// prune_destination_refs is explicitly disabled.
func mirrorPushOptions(mirrorOptions *mirrorcfg.MirroringOptions) helpers.MirrorPushOptions {
	return helpers.MirrorPushOptions{
		SkipPipelines: !mirrorOptions.TriggerBuilds(),
		KeepStaleRefs: !mirrorOptions.PruneStaleRefs(),
	}
}

// DisableProjectMirrorPull turns off pull mirroring on a destination project.
//
// GitLab keeps a pull-mirrored repository read-only, so a project left over from an
// earlier premium run (or a premium/ultimate destination now driven with
// --destination-force-freemium) would reject the clone/push mirroring that follows.
func (g *GitlabInstance) DisableProjectMirrorPull(destinationProject *gitlab.Project) error {
	if !destinationProject.Mirror {
		return nil
	}

	zap.L().Info("Disabling pull mirror on destination project before pushing", zap.String("project", destinationProject.PathWithNamespace))

	updatedProject, _, err := g.Gitlab.Projects.EditProject(destinationProject.ID, &gitlab.EditProjectOptions{
		Mirror: new(false),
	})
	if err != nil {
		return fmt.Errorf("failed to disable pull mirror for project %s: %w", destinationProject.PathWithNamespace, err)
	}

	destinationProject.Mirror = false

	if updatedProject != nil {
		g.AddProject(updatedProject)
	}

	return nil
}

// EnableProjectMirrorPull (re)configures the pull mirror for a project in the destination GitLab instance.
// It sets the source project URL, enables mirroring, and configures other options like triggering builds and overwriting diverged branches.
//
// This is called on every run, for every project (not just newly created ones): GitLab's pull
// mirror update endpoint unconditionally reassigns the mirror's "running user" to whichever user
// makes this call, so calling it every time is what allows changing the user running the script.
// That reassignment only takes effect if the calling user has Maintainer+ access on the
// destination project, which is why ClaimOwnershipToProject also needs to run on every run.
func (g *GitlabInstance) EnableProjectMirrorPull(sourceProject, destinationProject *gitlab.Project, mirrorOptions *mirrorcfg.MirroringOptions) error {
	zap.L().Debug("Reapplying project mirror pull", zap.String("sourceProject", sourceProject.HTTPURLToRepo), zap.String("destinationProject", destinationProject.HTTPURLToRepo))

	desiredMirrorTriggerBuilds := mirrorOptions.TriggerBuilds()

	_, _, err := g.Gitlab.Projects.ConfigureProjectPullMirror(destinationProject.ID, &gitlab.ConfigureProjectPullMirrorOptions{
		URL:                              &sourceProject.HTTPURLToRepo,
		OnlyMirrorProtectedBranches:      new(true),
		Enabled:                          new(true),
		MirrorOverwritesDivergedBranches: new(true),
		MirrorTriggerBuilds:              new(desiredMirrorTriggerBuilds),
	})
	if err != nil {
		return fmt.Errorf("failed to configure pull mirror for project %s: %w", destinationProject.PathWithNamespace, err)
	}

	return nil
}
