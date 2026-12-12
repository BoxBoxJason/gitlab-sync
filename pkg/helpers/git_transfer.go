package helpers

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// fetchRequest is a forced fetch of refSpecs from url into the bare repository
// at gitDir, without following tags: every tag a push carries is already
// covered by the refspecs, and following them on top would only make the
// result depend on the server's capabilities.
type fetchRequest struct {
	// auth authenticates the fetch, nil for anonymous access.
	auth     transport.AuthMethod
	gitDir   string
	url      string
	refSpecs []config.RefSpec
	// prune deletes the local refs the refspecs cover that the source no longer holds.
	prune bool
}

// fetchRefs runs request with the engine SetGitEngine chose. It returns the
// repository at request.gitDir, opened again when the git executable wrote to
// it: go-git keeps the list of packs it read, and would not see the new ones.
func fetchRefs(repo *git.Repository, request *fetchRequest) (*git.Repository, error) {
	executable := nativeGit()
	if executable == "" {
		err := repo.Fetch(&git.FetchOptions{
			RemoteName: git.DefaultRemoteName,
			RemoteURL:  request.url,
			RefSpecs:   request.refSpecs,
			Force:      true,
			Prune:      request.prune,
			Tags:       git.NoTags,
			Auth:       request.auth,
		})
		if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
			return nil, fmt.Errorf("failed to fetch %s: %w", request.url, err)
		}

		return repo, nil
	}

	args := []string{"fetch", "--force", "--no-tags", "--no-write-fetch-head", "--progress"}
	if request.prune {
		args = append(args, "--prune")
	}

	args = append(args, request.url)
	for _, refSpec := range request.refSpecs {
		args = append(args, refSpec.String())
	}

	progress, err := nativeTransfer{auth: request.auth, gitDir: request.gitDir, args: args}.run(executable)
	gitStats.bytesReceived.Add(transferredBytes(progress))

	if err != nil {
		return nil, fmt.Errorf("failed to fetch %s: %w", request.url, err)
	}

	reopened, err := git.PlainOpen(request.gitDir)
	if err != nil {
		return nil, fmt.Errorf("failed to open the repository fetched into %s: %w", request.gitDir, err)
	}

	err = refuseEmptyFetch(reopened, request.url)
	if err != nil {
		return nil, err
	}

	return reopened, nil
}

// refuseEmptyFetch fails like go-git does on an empty source: git fetches
// nothing from it without complaining, and the push would then delete every
// destination branch. An emptied source is never mirrored (see refsInSync).
func refuseEmptyFetch(repo *git.Repository, url string) error {
	refs, err := repo.References()
	if err != nil {
		return fmt.Errorf("failed to list the refs fetched from %s: %w", url, err)
	}

	defer refs.Close()

	held := false

	err = refs.ForEach(func(ref *plumbing.Reference) error {
		if ref.Type() == plumbing.HashReference {
			held = true

			return storer.ErrStop
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to list the refs fetched from %s: %w", url, err)
	}

	if !held {
		return fmt.Errorf("failed to fetch %s: %w", url, transport.ErrEmptyRemoteRepository)
	}

	return nil
}

// pushRequest is a forced push of refSpecs from the bare repository at gitDir
// to url, with options as push options.
type pushRequest struct {
	// remote is the go-git remote of url, which pushes with the go-git engine.
	remote *git.Remote
	// auth authenticates the push, nil for anonymous access.
	auth     transport.AuthMethod
	options  map[string]string
	gitDir   string
	url      string
	refSpecs []config.RefSpec
}

// pushRefs runs request with the engine SetGitEngine chose.
//
// The git executable reads the whole answer of the server, so unlike go-git
// (see drainPushTransport) it never leaves before GitLab ran its post-receive
// hooks.
func pushRefs(request *pushRequest) error {
	executable := nativeGit()
	if executable == "" {
		err := request.remote.Push(&git.PushOptions{
			RemoteName: destinationRemoteName,
			Force:      true,
			RefSpecs:   request.refSpecs,
			Auth:       request.auth,
			Options:    request.options,
		})
		if errors.Is(err, git.NoErrAlreadyUpToDate) {
			return nil
		}

		return err //nolint:wrapcheck // wrapped by pushMirror
	}

	// Without a refspec, git would push what push.default selects instead of nothing.
	if len(request.refSpecs) == 0 {
		return nil
	}

	args := []string{"push", "--force", "--progress"}

	// Sent like go-git sends them, key=value even for an empty value.
	for _, key := range slices.Sorted(maps.Keys(request.options)) {
		args = append(args, "--push-option="+key+"="+request.options[key])
	}

	args = append(args, request.url)
	for _, refSpec := range request.refSpecs {
		args = append(args, refSpec.String())
	}

	progress, err := nativeTransfer{auth: request.auth, gitDir: request.gitDir, args: args}.run(executable)
	gitStats.bytesSent.Add(transferredBytes(progress))

	return err
}

const (
	kibibyte = 1 << 10
	mebibyte = 1 << 20
	gibibyte = 1 << 30
)

// transferredPattern matches the progress line git ends a pack transfer
// with, e.g. "Receiving objects: 100% (902/902), 25.17 MiB | 31.80 MiB/s, done.".
var transferredPattern = regexp.MustCompile(`(?:Receiving|Writing) objects: 100% \(\d+/\d+\), ([\d.]+) (bytes|KiB|MiB|GiB)`)

// transferredBytes returns how many bytes the progress output of a git
// transfer reports, 0 when it does not say.
func transferredBytes(progress string) int64 {
	matches := transferredPattern.FindAllStringSubmatch(progress, -1)
	if matches == nil {
		return 0
	}

	last := matches[len(matches)-1]

	value, err := strconv.ParseFloat(last[1], 64)
	if err != nil {
		return 0
	}

	units := map[string]float64{"bytes": 1, "KiB": kibibyte, "MiB": mebibyte, "GiB": gibibyte}

	return int64(value * units[last[2]])
}
