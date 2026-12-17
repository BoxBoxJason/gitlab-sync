package mirroring

import (
	"fmt"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// mirrorReleasesWithAssets keeps the destination releases in sync with the source
// releases: missing releases are created, the asset links of every source release
// are mirrored (whether the release was just created or already existed), and the
// destination releases the source project does not have are deleted.
// releasesBeforeGit are the destination releases before the git mirroring ran (see
// ReleasesMirroringOptions): the ones it made disappear are cleaned up like the others.
// Every failure is logged as it happens via helpers.Report.
func (g *GitlabInstance) mirrorReleasesWithAssets(sourceGitlab *GitlabInstance, sourceProject, destinationProject *gitlab.Project, releasesBeforeGit []*gitlab.Release) {
	zap.L().Info("Starting release mirroring (with assets)", zap.String(RoleSource, sourceProject.HTTPURLToRepo), zap.String(RoleDestination, destinationProject.HTTPURLToRepo))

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

	existingReleases := releasesByTag(destinationReleases)
	sourceReleasesByTag := releasesByTag(sourceReleases)

	// Computed over every release, so that deleting a stale link of one release never
	// deletes a package file another release still links to.
	source := sourceGitlab.releaseAssetSource(sourceProject, sourceReleases)
	referenced := referencedPackageFiles(source, sourceReleases)

	var waitGroup sync.WaitGroup

	for tagName, sourceRelease := range sourceReleasesByTag {
		waitGroup.Go(func() {
			g.mirrorReleaseWithAssets(sourceGitlab, source, destinationProject, sourceRelease, existingReleases[tagName], referenced)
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

	zap.L().Info("release mirroring (with assets) completed", zap.String(RoleSource, sourceProject.HTTPURLToRepo), zap.String(RoleDestination, destinationProject.HTTPURLToRepo))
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

// mirrorReleaseWithAssets creates sourceRelease in the destination project when
// existingRelease (its destination counterpart) is nil, then mirrors its asset links.
func (g *GitlabInstance) mirrorReleaseWithAssets(sourceGitlab *GitlabInstance, source *releaseAssetSource, destinationProject *gitlab.Project, sourceRelease, existingRelease *gitlab.Release, referenced map[genericPackageFile]struct{}) {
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

			return
		}
	}

	g.mirrorReleaseLinks(sourceGitlab, source, destinationProject, sourceRelease, existingLinks, referenced)
}

// MirrorReleaseAssets mirrors the links of a source release to the destination
// release (see MirrorReleaseAsset), then deletes the destination links the source
// release no longer has (see DeleteStaleReleaseAsset). existingLinks are the links
// of the destination release, matched by name. referenced are the destination
// package files used by the links of every source release of the project; when
// nil, only the links of release are considered.
// Every failure is logged as it happens via helpers.Report.
func (g *GitlabInstance) MirrorReleaseAssets(sourceGitlab *GitlabInstance, sourceProject, destinationProject *gitlab.Project, release *gitlab.Release, existingLinks []*gitlab.ReleaseLink, referenced map[genericPackageFile]struct{}) {
	source := sourceGitlab.releaseAssetSource(sourceProject, []*gitlab.Release{release})
	g.mirrorReleaseLinks(sourceGitlab, source, destinationProject, release, existingLinks, referenced)
}

// mirrorReleaseLinks is MirrorReleaseAssets with the files of the source project
// located by source.
func (g *GitlabInstance) mirrorReleaseLinks(sourceGitlab *GitlabInstance, source *releaseAssetSource, destinationProject *gitlab.Project, release *gitlab.Release, existingLinks []*gitlab.ReleaseLink, referenced map[genericPackageFile]struct{}) {
	if referenced == nil {
		referenced = referencedPackageFiles(source, []*gitlab.Release{release})
	}

	linksByName := make(map[string]*gitlab.ReleaseLink, len(existingLinks))
	for _, link := range existingLinks {
		if link != nil {
			linksByName[link.Name] = link
		}
	}

	for _, plan := range planReleaseAssets(source, release) {
		existingLink := linksByName[plan.Link.Name]

		operation := telemetry.OperationCreate
		if existingLink != nil {
			operation = telemetry.OperationSync
		}

		err := g.MirrorReleaseAsset(sourceGitlab, destinationProject, release.TagName, plan, existingLink)
		telemetry.RecordEntity(telemetry.EntityAsset, operation, telemetry.OutcomeOf(err))

		if err != nil {
			helpers.Report(fmt.Errorf("failed to mirror asset %s of release %s in project %s: %w", plan.Link.Name, release.TagName, destinationProject.HTTPURLToRepo, err))
		}

		delete(linksByName, plan.Link.Name)
	}

	// What is left are the destination links the source release does not have.
	for _, staleLink := range linksByName {
		err := g.DeleteStaleReleaseAsset(destinationProject, release.TagName, staleLink, referenced)
		telemetry.RecordEntity(telemetry.EntityAsset, telemetry.OperationDelete, telemetry.OutcomeOf(err))

		if err != nil {
			helpers.Report(fmt.Errorf("failed to delete asset %s of release %s in project %s: %w", staleLink.Name, release.TagName, destinationProject.HTTPURLToRepo, err))
		}
	}
}
