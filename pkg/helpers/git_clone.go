package helpers

import (
	"errors"
	"fmt"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// cloneBareMirror clones sourceURL into path as a bare repository holding the
// refs refSpecs select (see fetchRefSpecs). Its origin remote is configured as a
// mirror, like a mirror clone, so a cache entry looks the same whatever made it.
func cloneBareMirror(path, sourceURL string, pullAuth transport.AuthMethod, refSpecs []config.RefSpec) (*git.Repository, error) {
	gitStats.clones.Add(1)

	repo, err := git.PlainInit(path, true)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize the local repository: %w", err)
	}

	_, err = repo.CreateRemote(&config.RemoteConfig{
		Name:   git.DefaultRemoteName,
		URLs:   []string{sourceURL},
		Fetch:  []config.RefSpec{config.RefSpec(mirrorRefSpec)},
		Mirror: true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to configure the origin remote: %w", err)
	}

	err = repo.Fetch(&git.FetchOptions{
		RemoteName: git.DefaultRemoteName,
		RefSpecs:   refSpecs,
		Force:      true,
		// Every tag is already covered by the refspecs (see fetchMirror).
		Tags: git.NoTags,
		Auth: pullAuth,
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil, fmt.Errorf("failed to clone source repository locally: %w", err)
	}

	return repo, nil
}
