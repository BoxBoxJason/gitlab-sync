package mirroring

import (
	"fmt"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// mirrorReleasesInSync keeps the destination releases in sync with the source
// releases: missing releases are created, the asset links of every source release
// are mirrored when options.MirrorAssets is set (whether the release was just created
// or already existed), and the destination releases the source project does not have
// are deleted. With options.KeepLatest, only the latest source releases count: the
// destination releases outside of them are deleted like the ones the source lacks.
// options.DestinationReleasesBeforeGit are the destination releases before the git
// mirroring ran: the ones it made disappear are cleaned up like the others.
// Every failure is logged as it happens via helpers.Report.
func (g *GitlabInstance) mirrorReleasesInSync(sourceGitlab *GitlabInstance, sourceProject, destinationProject *gitlab.Project, options ReleasesMirroringOptions) {
	releasesBeforeGit := options.DestinationReleasesBeforeGit

	zap.L().Info("Starting release mirroring (in sync)", zap.String(RoleSource, sourceProject.HTTPURLToRepo), zap.String(RoleDestination, destinationProject.HTTPURLToRepo))

	destinationReleases, err := g.FetchProjectReleases(destinationProject)
	if err != nil {
		helpers.Report(fmt.Errorf("failed to fetch existing release for destination project %s: %w", destinationProject.HTTPURLToRepo, err))

		return
	}

	sourceReleases, err := sourceGitlab.FetchProjectReleases(sourceProject)
	if err != nil {
		helpers.Report(fmt.Errorf("failed to fetch release for source project %s: %w", sourceProject.HTTPURLToRepo, err))

		return
	}

	// Only the releases that are kept count from here on.
	sourceReleases = keepLatestReleases(sourceReleases, options.KeepLatest, sourceProject)

	existingReleases := releasesByTag(destinationReleases)
	sourceReleasesByTag := releasesByTag(sourceReleases)

	// Computed over every kept release, so that deleting a stale link of one release
	// never deletes a package file another kept release still links to.
	referenced := referencedPackageFiles(instanceRootURL(sourceGitlab.Gitlab), sourceReleases)

	var waitGroup sync.WaitGroup

	for tagName, sourceRelease := range sourceReleasesByTag {
		waitGroup.Go(func() {
			existingLinks, present := g.ensureRelease(destinationProject, sourceRelease, existingReleases[tagName])
			if present && options.MirrorAssets {
				g.MirrorReleaseAssets(sourceGitlab, destinationProject, sourceRelease, existingLinks, referenced)
			}
		})
	}

	// Releases the source project no longer has (matched by tag name).
	for tagName, destinationRelease := range existingReleases {
		if _, exists := sourceReleasesByTag[tagName]; exists {
			continue
		}

		waitGroup.Go(func() {
			deleteErr := g.DeleteStaleRelease(destinationProject, destinationRelease, referenced)
			telemetry.RecordEntity(telemetry.EntityRelease, telemetry.OperationDelete, telemetry.OutcomeOf(deleteErr))
			helpers.Report(deleteErr)
		})
	}

	// Releases the git mirroring already removed along with their tag: only their files are left.
	for _, vanishedRelease := range vanishedReleases(sourceReleasesByTag, existingReleases, releasesBeforeGit) {
		zap.L().Info("Cleaning up the files of a release deleted along with its tag", zap.String("release", vanishedRelease.TagName), zap.String(RoleDestination, destinationProject.HTTPURLToRepo))

		waitGroup.Go(func() {
			helpers.Report(g.CleanUpReleaseFiles(destinationProject, vanishedRelease, referenced))
		})
	}

	waitGroup.Wait()

	zap.L().Info("release mirroring (in sync) completed", zap.String(RoleSource, sourceProject.HTTPURLToRepo), zap.String(RoleDestination, destinationProject.HTTPURLToRepo))
}

// keepLatestReleases returns the keepLatest latest releases (all of them when it is 0),
// logging the ones that are left out.
func keepLatestReleases(releases []*gitlab.Release, keepLatest int, sourceProject *gitlab.Project) []*gitlab.Release {
	window := selectLatestReleases(releases, keepLatest)

	for _, skipped := range window.Skipped {
		zap.L().Info("Skipping a release that is not among the latest ones", zap.String("release", skipped.TagName), zap.Int("keep_latest", keepLatest), zap.String(RoleSource, sourceProject.HTTPURLToRepo))
	}

	return window.Kept
}

// vanishedReleases returns the releases of releasesBeforeGit (see
// ReleasesMirroringOptions) that the destination no longer has (existingReleases),
// and that the source does not have either: GitLab deleted them along with the tag
// the git mirroring removed. They cannot be deleted again - GitLab answers 403 for
// a release that does not exist - so only their files are left to clean up.
func vanishedReleases(sourceReleases, existingReleases map[string]*gitlab.Release, releasesBeforeGit []*gitlab.Release) []*gitlab.Release {
	var vanished []*gitlab.Release

	for tagName, release := range releasesByTag(releasesBeforeGit) {
		_, inSource := sourceReleases[tagName]
		_, stillThere := existingReleases[tagName]

		if !inSource && !stillThere {
			vanished = append(vanished, release)
		}
	}

	return vanished
}

// ensureRelease creates sourceRelease in the destination project when existingRelease
// (its destination counterpart) is nil. It returns the links the destination release
// already has, and whether the release is there (false when its creation failed).
func (g *GitlabInstance) ensureRelease(destinationProject *gitlab.Project, sourceRelease, existingRelease *gitlab.Release) ([]*gitlab.ReleaseLink, bool) {
	var existingLinks []*gitlab.ReleaseLink

	if existingRelease != nil {
		zap.L().Debug("release already exists", zap.String("release", sourceRelease.TagName), zap.String(RoleDestination, destinationProject.HTTPURLToRepo))

		existingLinks = existingRelease.Assets.Links

		// The release itself is left as it is; only its assets are synchronized (and counted).
		telemetry.RecordEntity(telemetry.EntityRelease, telemetry.OperationSync, telemetry.OutcomeSuccess)
	} else {
		err := g.MirrorRelease(destinationProject, sourceRelease)
		telemetry.RecordEntity(telemetry.EntityRelease, telemetry.OperationCreate, telemetry.OutcomeOf(err))

		if err != nil {
			helpers.Report(fmt.Errorf("failed to create release %s in project %s: %w", sourceRelease.TagName, destinationProject.HTTPURLToRepo, err))

			return nil, false
		}
	}

	return existingLinks, true
}
