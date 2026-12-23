package helpers

import (
	"errors"
	"fmt"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"go.uber.org/zap"
)

// BranchRewrites names the destination branches whose commits a mirroring push drops.
type BranchRewrites struct {
	// Overwritten are the branches the push moves to a commit that does not descend from the current one.
	Overwritten []string
	// Deleted are the branches the push deletes.
	Deleted []string
}

// BranchGate has the destination accept the branch rewrites of a push.
type BranchGate interface {
	// Open is called with the branches a push rewrites, before it. The push runs even when it fails.
	Open(rewrites BranchRewrites) error //nolint:unused // the parameter of an interface method has no use
	// Restore undoes Open. It is called once the push is over, whether it succeeded
	// or not, and even when Open failed.
	Restore() error
}

// pushThroughGate runs push with the gate of the options open when the push of repo to remote rewrites branches.
// Without a gate, or without a rewritten branch, it only runs push.
//
//proof:protections/settings-are-restored
func (o MirrorPushOptions) pushThroughGate(repo *git.Repository, remote *git.Remote, pushAuth transport.AuthMethod, push func() error) error {
	if o.Gate == nil {
		return push()
	}

	rewrites, err := o.branchRewrites(repo, remote, pushAuth)
	if err != nil {
		return err
	}

	if len(rewrites.Overwritten) == 0 && len(rewrites.Deleted) == 0 {
		return push()
	}

	openErr := o.Gate.Open(rewrites)

	var restoreErr error

	pushErr := func() error {
		defer func() { restoreErr = o.Gate.Restore() }()

		return push()
	}()

	if pushErr == nil && openErr != nil {
		zap.L().Warn("The push succeeded although the protected branches could not all be opened", zap.Error(openErr))

		openErr = nil
	}

	return errors.Join(pushErr, openErr, restoreErr)
}

// branchRewrites lists the branches of remote that a mirroring push of repo rewrites.
// The stale branches are left out with KeepStaleRefs, which keeps them.
func (o MirrorPushOptions) branchRewrites(repo *git.Repository, remote *git.Remote, pushAuth transport.AuthMethod) (BranchRewrites, error) {
	destinationRefs, err := listDestinationRefs(remote, pushAuth)
	if err != nil {
		return BranchRewrites{}, err
	}

	overwritten, err := overwrittenBranches(repo, destinationRefs)
	if err != nil {
		return BranchRewrites{}, err
	}

	rewrites := BranchRewrites{Overwritten: overwritten}
	if o.KeepStaleRefs {
		return rewrites, nil
	}

	heldRefs, err := localRefNames(repo)
	if err != nil {
		return BranchRewrites{}, err
	}

	for _, name := range staleRefs(destinationRefs, heldRefs) {
		if name.IsBranch() {
			rewrites.Deleted = append(rewrites.Deleted, name.Short())
		}
	}

	return rewrites, nil
}

// overwrittenBranches lists the branches among destinationRefs that repo holds at a
// commit that does not descend from the destination one.
func overwrittenBranches(repo *git.Repository, destinationRefs []*plumbing.Reference) ([]string, error) {
	var overwritten []string

	for _, ref := range destinationRefs {
		if ref.Type() != plumbing.HashReference || !ref.Name().IsBranch() {
			continue
		}

		held, err := repo.Reference(ref.Name(), true)
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("failed to read the local reference %s: %w", ref.Name(), err)
		}

		descends, err := descendsFrom(repo, held.Hash(), ref.Hash())
		if err != nil {
			return nil, fmt.Errorf("failed to compare the histories of %s: %w", ref.Name(), err)
		}

		if !descends {
			overwritten = append(overwritten, ref.Name().Short())
		}
	}

	return overwritten, nil
}

// descendsFrom tells whether the commit head of repo is ancestor or descends from it.
// It does not when repo lacks ancestor: repo holds the whole history of head.
func descendsFrom(repo *git.Repository, head, ancestor plumbing.Hash) (bool, error) {
	if head == ancestor {
		return true, nil
	}

	ancestorCommit, err := repo.CommitObject(ancestor)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("failed to read the commit %s: %w", ancestor, err)
	}

	headCommit, err := repo.CommitObject(head)
	if err != nil {
		return false, fmt.Errorf("failed to read the commit %s: %w", head, err)
	}

	descends, err := ancestorCommit.IsAncestor(headCommit)
	if err != nil {
		return false, fmt.Errorf("failed to walk the history of %s: %w", head, err)
	}

	return descends, nil
}
