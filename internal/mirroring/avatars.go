package mirroring

import (
	"bytes"
	"fmt"
	"io"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
)

// avatarOwner is a group or project an avatar is copied from or to.
type avatarOwner struct {
	// url locates the group or project in the logs and errors.
	url       string
	avatarURL string
}

// CopyProjectAvatar copies the avatar of the source project to the destination
// project, unless the destination has one or the source has none.
func (g *GitlabInstance) CopyProjectAvatar(destinationGitlabInstance *GitlabInstance, destinationProject, sourceProject *gitlab.Project) error {
	return copyAvatar(
		"project",
		avatarOwner{url: sourceProject.HTTPURLToRepo, avatarURL: sourceProject.AvatarURL},
		avatarOwner{url: destinationProject.HTTPURLToRepo, avatarURL: destinationProject.AvatarURL},
		func() (*bytes.Reader, *gitlab.Response, error) {
			return g.Gitlab.Projects.DownloadAvatar(sourceProject.ID)
		},
		func(avatar io.Reader, filename string) error {
			_, _, err := destinationGitlabInstance.Gitlab.Projects.UploadAvatar(destinationProject.ID, avatar, filename)

			return err //nolint:wrapcheck // wrapped by copyAvatar
		},
	)
}

// copyGroupAvatar copies the avatar of the source group to the destination
// group, unless the destination has one or the source has none.
func (g *GitlabInstance) copyGroupAvatar(destinationGitlabInstance *GitlabInstance, destinationGroup, sourceGroup *gitlab.Group) error {
	return copyAvatar(
		"group",
		avatarOwner{url: sourceGroup.WebURL, avatarURL: sourceGroup.AvatarURL},
		avatarOwner{url: destinationGroup.WebURL, avatarURL: destinationGroup.AvatarURL},
		func() (*bytes.Reader, *gitlab.Response, error) {
			return g.Gitlab.Groups.DownloadAvatar(sourceGroup.ID)
		},
		func(avatar io.Reader, filename string) error {
			_, _, err := destinationGitlabInstance.Gitlab.Groups.UploadAvatar(destinationGroup.ID, avatar, filename)

			return err //nolint:wrapcheck // wrapped by copyAvatar
		},
	)
}

// copyAvatar uploads what download returns, under a file name based on the
// current time. It does nothing when the destination has an avatar or the source
// has none. kind is "group" or "project".
func copyAvatar(kind string, source, destination avatarOwner, download func() (*bytes.Reader, *gitlab.Response, error), upload func(avatar io.Reader, filename string) error) error {
	if destination.avatarURL != "" {
		zap.L().Debug("Avatar already set, skipping", zap.String(kind, destination.url), zap.String("path", destination.avatarURL))

		return nil
	}

	// Downloading an avatar that does not exist would answer 404.
	if source.avatarURL == "" {
		zap.L().Debug("No avatar on the source, skipping", zap.String(kind, source.url))

		return nil
	}

	zap.L().Debug("Copying "+kind+" avatar", zap.String(RoleSource, source.url), zap.String(RoleDestination, destination.url))

	avatar, _, err := download()
	if err != nil {
		return fmt.Errorf("failed to download avatar for %s %s: %w", kind, source.url, err)
	}

	err = upload(avatar, fmt.Sprintf("avatar-%d.png", time.Now().Unix()))
	if err != nil {
		return fmt.Errorf("failed to upload avatar for %s %s: %w", kind, destination.url, err)
	}

	return nil
}
