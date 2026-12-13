package helpers

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage/memory"
	"go.uber.org/zap"
)

// probeRemoteName names the in-memory remote the refs of a repository are listed
// through. It is never written anywhere.
const probeRemoteName = "probe"

// MirrorSlots bounds what MirrorRepo runs at once. A nil *MirrorSlots, like a
// nil field, means no bound.
type MirrorSlots struct {
	// Transfer is held from the clone or fetch of the source to the end of the
	// push to the destination.
	Transfer func() (release func())
	// Probe is held while the refs of both repositories are listed, to tell
	// whether a transfer is needed at all. A listing costs about what an API
	// request does, far less than a transfer, so it usually gets a wider bound.
	Probe func() (release func())
}

func (s *MirrorSlots) holdTransfer() func() {
	if s == nil {
		return func() {}
	}

	return holdSlot(s.Transfer)
}

func (s *MirrorSlots) holdProbe() func() {
	if s == nil {
		return func() {}
	}

	return holdSlot(s.Probe)
}

// refProbe is what listing the refs of both repositories tells before a mirroring.
type refProbe struct {
	// source are the refs the source advertises, nil when they could not be listed.
	source []*plumbing.Reference
	// upToDate tells that the destination already holds what the mirroring would
	// leave it with: there is nothing to transfer.
	upToDate bool
}

// probeRefs lists the refs of both repositories and compares them (see refsInSync).
//
// A listing that fails is not an error: the mirroring then runs as if the
// destination were out of date, and reports the actual failure itself.
func probeRefs(sourceURL, destinationURL string, pullAuth, pushAuth transport.AuthMethod, pushOptions MirrorPushOptions, slots *MirrorSlots) refProbe {
	release := slots.holdProbe()
	defer release()

	sourceRefs, err := listRemoteRefs(sourceURL, pullAuth)
	if err != nil {
		zap.L().Debug("Could not list the source references, mirroring without comparing", zap.String("sourceURL", sourceURL), zap.Error(err))

		return refProbe{}
	}

	destinationRefs, err := listRemoteRefs(destinationURL, pushAuth)
	if err != nil {
		zap.L().Debug("Could not list the destination references, mirroring without comparing", zap.String("destinationURL", destinationURL), zap.Error(err))

		return refProbe{source: sourceRefs}
	}

	return refProbe{
		source:   sourceRefs,
		upToDate: refsInSync(sourceRefs, destinationRefs, pushOptions),
	}
}

// listRemoteRefs lists the refs a repository advertises, leaving out the peeled
// entries ("refs/tags/v1^{}"), which are not refs of their own. An empty
// repository has no refs.
func listRemoteRefs(url string, auth transport.AuthMethod) ([]*plumbing.Reference, error) {
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: probeRemoteName, URLs: []string{url}})

	refs, err := remote.List(&git.ListOptions{Auth: auth, PeelingOption: git.IgnorePeeled})
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return []*plumbing.Reference{}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("failed to list the references of %s: %w", url, err)
	}

	return refs, nil
}

// pushableNamespace returns the namespace of a ref ("heads" for refs/heads/main)
// when a mirroring push carries it: a ref nested in a namespace GitLab accepts
// writes to (see isGitLabHiddenRefNamespace). Refs right under refs/ (refs/stash)
// are refused by every git server, and HEAD is never pushed.
func pushableNamespace(name plumbing.ReferenceName) (string, bool) {
	relativeName, underRefs := strings.CutPrefix(name.String(), "refs/")
	if !underRefs {
		return "", false
	}

	namespace, _, nested := strings.Cut(relativeName, "/")
	if !nested || isGitLabHiddenRefNamespace(namespace) {
		return "", false
	}

	return namespace, true
}

// refsInSync tells whether destination already holds what mirroring source onto
// it would leave it with, so that the mirroring has nothing to transfer: every
// pushable source ref is held (see sourceRefsHeld) and, unless the stale refs
// are kept, the push would delete nothing (see staleRefsLeft).
//
// A source with nothing to push is only in sync with a destination holding no
// branch or tag either: a source that was emptied is never taken for an up to
// date one, and its mirroring fails as the clone of an empty repository does.
//
//proof:git/push-converges
func refsInSync(source, destination []*plumbing.Reference, pushOptions MirrorPushOptions) bool {
	if !sourceRefsHeld(source, destination) {
		return false
	}

	if len(pushableNamespaces(source)) == 0 && holdsBranchOrTag(destination) {
		return false
	}

	return pushOptions.KeepStaleRefs || !staleRefsLeft(source, destination)
}

// sourceRefsHeld tells whether every pushable source ref (see pushableNamespace)
// is on the destination, pointing at the same object. The other destination
// refs (refs/merge-requests, ...) belong to the destination instance and are
// never touched by a mirroring, so they are not compared.
func sourceRefsHeld(source, destination []*plumbing.Reference) bool {
	destinationHashes := make(map[plumbing.ReferenceName]plumbing.Hash, len(destination))
	for _, ref := range destination {
		if ref.Type() == plumbing.HashReference {
			destinationHashes[ref.Name()] = ref.Hash()
		}
	}

	for _, ref := range source {
		if _, pushable := pushableNamespace(ref.Name()); !pushable || ref.Type() != plumbing.HashReference {
			continue
		}

		if hash, held := destinationHashes[ref.Name()]; !held || hash != ref.Hash() {
			return false
		}
	}

	return true
}

// holdsBranchOrTag tells whether refs hold a branch or a tag.
func holdsBranchOrTag(refs []*plumbing.Reference) bool {
	return slices.ContainsFunc(refs, func(ref *plumbing.Reference) bool {
		return ref.Type() == plumbing.HashReference && (ref.Name().IsBranch() || ref.Name().IsTag())
	})
}

// staleRefsLeft tells whether the destination has a branch or tag the source
// does not hold, its default branch aside: a push deletes them, except the
// default branch, which it never deletes (see staleDestinationRefs).
func staleRefsLeft(source, destination []*plumbing.Reference) bool {
	sourceNames := make(map[plumbing.ReferenceName]struct{}, len(source))
	for _, ref := range source {
		sourceNames[ref.Name()] = struct{}{}
	}

	defaultBranch := advertisedHeadBranch(destination)

	for _, ref := range destination {
		name := ref.Name()
		if ref.Type() != plumbing.HashReference || !name.IsBranch() && !name.IsTag() || name == defaultBranch {
			continue
		}

		if _, held := sourceNames[name]; !held {
			return true
		}
	}

	return false
}

// fetchRefSpecs returns the refspecs fetching only what a mirroring push carries:
// one per pushable namespace the source holds (see pushableNamespace), so the refs
// GitLab keeps for itself (refs/merge-requests, ...) and their objects are never
// downloaded. Without a listing of the source (nil), or when the source holds
// nothing pushable, every ref is fetched, as a mirror clone does.
//
// The refspecs are not forced: the fetch forces its updates through
// FetchOptions.Force instead (see mirrorFetchRefSpec).
//
//proof:git/push-converges
func fetchRefSpecs(sourceRefs []*plumbing.Reference) []config.RefSpec {
	namespaces := pushableNamespaces(sourceRefs)
	if len(namespaces) == 0 {
		return []config.RefSpec{mirrorFetchRefSpec}
	}

	refSpecs := make([]config.RefSpec, 0, len(namespaces))
	for _, namespace := range slices.Sorted(maps.Keys(namespaces)) {
		refSpecs = append(refSpecs, config.RefSpec("refs/"+namespace+"/*:refs/"+namespace+"/*"))
	}

	return refSpecs
}

// pushableNamespaces returns the pushable namespaces refs hold.
func pushableNamespaces(refs []*plumbing.Reference) map[string]struct{} {
	namespaces := make(map[string]struct{})

	for _, ref := range refs {
		if ref.Type() != plumbing.HashReference {
			continue
		}

		if namespace, pushable := pushableNamespace(ref.Name()); pushable {
			namespaces[namespace] = struct{}{}
		}
	}

	return namespaces
}

// dropUnfetchedRefs deletes the local refs outside the namespaces sourceRefs
// holds, which a fetch limited to them (see fetchRefSpecs) neither updates nor
// prunes: the refs GitLab keeps for itself that a cache entry made by an earlier
// version still holds, and the namespaces the source no longer has. The entry
// then holds exactly what the next push carries. Their objects stay until the
// repository is garbage collected.
//
// Without a listing of the source (nil), every ref was fetched and pruned, and
// nothing is dropped.
func dropUnfetchedRefs(repo *git.Repository, sourceRefs []*plumbing.Reference) error {
	namespaces := pushableNamespaces(sourceRefs)
	if len(namespaces) == 0 {
		return nil
	}

	iter, err := repo.References()
	if err != nil {
		return fmt.Errorf("failed to list the local references: %w", err)
	}

	var dropped []plumbing.ReferenceName

	err = iter.ForEach(func(ref *plumbing.Reference) error {
		relativeName, underRefs := strings.CutPrefix(ref.Name().String(), "refs/")
		if !underRefs {
			return nil
		}

		namespace, _, _ := strings.Cut(relativeName, "/")
		if _, kept := namespaces[namespace]; !kept {
			dropped = append(dropped, ref.Name())
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to read the local references: %w", err)
	}

	for _, name := range dropped {
		err = repo.Storer.RemoveReference(name)
		if err != nil {
			return fmt.Errorf("failed to drop the local reference %s: %w", name, err)
		}
	}

	return nil
}
