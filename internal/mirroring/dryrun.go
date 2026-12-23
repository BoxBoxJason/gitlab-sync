package mirroring

import (
	"fmt"
	"os"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// DryRun prints the groups and projects that would be created or updated in dry run mode.
func (g *GitlabInstance) DryRun(sourceGitlabInstance *GitlabInstance, mirrorMapping *mirrorcfg.MirrorMapping) {
	zap.L().Info("Dry run mode enabled, will not create groups or projects")
	zap.L().Info("Groups that will be created (or updated if they already exist):")

	for sourceGroupPath, copyOptions := range mirrorMapping.GroupsSnapshot() {
		if sourceGroup := sourceGitlabInstance.GetGroup(sourceGroupPath); sourceGroup != nil {
			_, err := fmt.Fprintf(os.Stdout, "  - %s (source gitlab) -> %s (destination gitlab)\n", sourceGroup.WebURL, copyOptions.DestinationPath)
			if err != nil {
				helpers.ReportNonBlocking(fmt.Errorf("failed to print group dry-run output: %w", err))

				return
			}
		}
	}

	zap.L().Info("Projects that will be created (or updated if they already exist):")

	for sourceProjectPath, copyOptions := range mirrorMapping.ProjectsSnapshot() {
		sourceProject := sourceGitlabInstance.GetProject(sourceProjectPath)
		if sourceProject == nil {
			continue
		}

		err := g.dryRunProject(sourceGitlabInstance, sourceProject, copyOptions)
		if err != nil {
			helpers.ReportNonBlocking(err)

			return
		}
	}

	zap.L().Info("Dry run completed")
}

// dryRunProject prints what mirroring the source project would do on the destination.
func (g *GitlabInstance) dryRunProject(sourceGitlabInstance *GitlabInstance, sourceProject *gitlab.Project, copyOptions *mirrorcfg.MirroringOptions) error {
	_, err := fmt.Fprintf(os.Stdout, "  - %s (source gitlab) -> %s (destination gitlab)\n", sourceProject.WebURL, copyOptions.DestinationPath)
	if err != nil {
		return fmt.Errorf("failed to print project dry-run output: %w", err)
	}

	err = g.dryRunCICDCatalog(copyOptions)
	if err != nil {
		return err
	}

	if helpers.Deref(copyOptions.MirrorReleases, false) {
		err = g.DryRunReleases(sourceGitlabInstance, sourceProject, copyOptions)
		if err != nil {
			return fmt.Errorf("failed to dry run releases: %w", err)
		}
	}

	return nil
}

// dryRunCICDCatalog prints that the destination project would be removed from the CI/CD catalog, when it would.
func (g *GitlabInstance) dryRunCICDCatalog(copyOptions *mirrorcfg.MirroringOptions) error {
	project := g.GetProject(copyOptions.DestinationPath)
	if project == nil || copyOptions.InCICDCatalog() {
		return nil
	}

	inCatalog := g.cicdCatalogState(project)
	if inCatalog == nil || !*inCatalog {
		return nil
	}

	_, err := fmt.Fprintf(os.Stdout, "    - %s will be removed from the CI/CD catalog\n", copyOptions.DestinationPath)
	if err != nil {
		return fmt.Errorf("failed to print CI/CD catalog dry-run output: %w", err)
	}

	return nil
}
