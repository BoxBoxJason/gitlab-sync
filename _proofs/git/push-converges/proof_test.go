//proof:target pkg/helpers

package helpers

import (
	"maps"
	"math/rand/v2"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// convergeNames are the refs of the generated repositories, none nested under another.
var convergeNames = []string{
	"refs/heads/main", "refs/heads/dev", "refs/heads/release/1", "refs/tags/v1", "refs/tags/v2", "refs/notes/commits",
	"refs/merge-requests/1/head", "refs/keep-around/a",
}

// convergeRefs returns the refs of repo other than HEAD, with their hashes.
func convergeRefs(t *testing.T, repo *git.Repository) map[string]string {
	t.Helper()

	iter, err := repo.References()
	if err != nil {
		t.Fatal(err)
	}

	refs := map[string]string{}

	err = iter.ForEach(func(ref *plumbing.Reference) error {
		if ref.Type() == plumbing.HashReference {
			refs[ref.Name().String()] = ref.Hash().String()
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return refs
}

// convergeShuffle gives repo a random subset of convergeNames, on random commits. One branch always stays when
// keepBranch is set.
func convergeShuffle(t *testing.T, random *rand.Rand, repo *git.Repository, keepBranch bool) {
	t.Helper()

	first := commitOn(t, repo, "first")
	commits := []plumbing.Hash{first, commitOn(t, repo, "second", first), commitOn(t, repo, "other")}

	for index, name := range convergeNames {
		if random.IntN(2) == 0 && (index > 0 || !keepBranch) {
			err := repo.Storer.RemoveReference(plumbing.ReferenceName(name))
			if err != nil {
				t.Fatal(err)
			}

			continue
		}

		setRef(t, repo, name, commits[random.IntN(len(commits))])
	}
}

// convergeCopy gives destination the refs of source, but for one ref at most.
func convergeCopy(t *testing.T, random *rand.Rand, source, destination *git.Repository) {
	t.Helper()

	convergeShuffle(t, random, destination, false)

	held, changed := convergeRefs(t, source), random.IntN(len(convergeNames)+1)

	for index, name := range convergeNames {
		hash := held[name]

		switch {
		case index == changed:
		case hash != "":
			setRef(t, destination, name, plumbing.NewHash(hash))
		default:
			err := destination.Storer.RemoveReference(plumbing.ReferenceName(name))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

// convergeInit creates a bare repository whose HEAD is head.
func convergeInit(t *testing.T, head string) (string, *git.Repository) {
	t.Helper()

	dir := t.TempDir()

	repo, err := git.PlainInit(dir, true)
	if err != nil {
		t.Fatal(err)
	}

	err = repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.ReferenceName(head)))
	if err != nil {
		t.Fatal(err)
	}

	return dir, repo
}

// TestProofPushConverges mirrors random repositories, with a cache or without. The destination ends up with every
// pushable source ref and, unless they are kept, no other branch or tag than its default branch. Its other refs are
// left alone, it is then in sync, and pushing to a destination in sync changes nothing.
func TestProofPushConverges(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(7, 8))

	for run := range 40 {
		sourceDir, source := convergeInit(t, "refs/heads/main")
		head := convergeNames[random.IntN(3)]
		destinationDir, destination := convergeInit(t, head)
		options := MirrorPushOptions{KeepStaleRefs: random.IntN(4) == 0}

		var cache *GitCache

		if random.IntN(2) == 0 {
			var err error

			cache, err = NewGitCache(t.TempDir(), 0)
			if err != nil {
				t.Fatal(err)
			}
		}

		// With a cache, the later turns fetch into the entry of the earlier ones.
		for turn := range 3 {
			convergeShuffle(t, random, source, true)

			if random.IntN(2) == 0 {
				convergeShuffle(t, random, destination, false)
			} else {
				convergeCopy(t, random, source, destination)
			}

			before, wanted := convergeRefs(t, destination), convergeRefs(t, source)

			err := MirrorRepo(cache, fileScheme+sourceDir, fileScheme+destinationDir, nil, nil, options, nil)
			if err != nil {
				t.Fatalf("run %d.%d: %v", run, turn, err)
			}

			after := convergeRefs(t, destination)
			convergeCheck(t, wanted, before, after, head, options.KeepStaleRefs)

			if t.Failed() {
				t.Fatalf("run %d.%d: %v mirrored to %v (HEAD %s) gave %v", run, turn, wanted, before, head, after)
			}

			convergePushAgain(t, sourceDir, destinationDir, destination, options)
		}
	}
}

// convergeCheck compares each ref of the destination after the push with what the model gives.
func convergeCheck(t *testing.T, source, before, after map[string]string, head string, keepStale bool) {
	t.Helper()

	for _, name := range convergeNames {
		ref := plumbing.ReferenceName(name)
		_, pushable := pushableNamespace(ref)

		want := before[name]

		switch {
		case pushable && source[name] != "":
			want = source[name]
		case (ref.IsBranch() || ref.IsTag()) && name != head && !keepStale:
			want = ""
		default:
		}

		if after[name] != want {
			t.Errorf("%s is %q, want %q", name, after[name], want)
		}
	}
}

// convergePushAgain pushes to a destination that must be in sync, without the comparison MirrorRepo starts with.
func convergePushAgain(t *testing.T, sourceDir, destinationDir string, destination *git.Repository, options MirrorPushOptions) {
	t.Helper()

	sourceRefs, err := listRemoteRefs(fileScheme+sourceDir, nil)
	if err != nil {
		t.Fatal(err)
	}

	destinationRefs, err := listRemoteRefs(fileScheme+destinationDir, nil)
	if err != nil {
		t.Fatal(err)
	}

	if !refsInSync(sourceRefs, destinationRefs, options) {
		t.Fatalf("not in sync after a push: %v and %v", sourceRefs, destinationRefs)
	}

	before := convergeRefs(t, destination)
	cloneDir := t.TempDir()

	clone, err := cloneBareMirror(cloneDir, fileScheme+sourceDir, nil, fetchRefSpecs(sourceRefs))
	if err != nil {
		t.Fatal(err)
	}

	err = pushMirror(clone, cloneDir, fileScheme+destinationDir, nil, options)
	if err != nil {
		t.Fatal(err)
	}

	if after := convergeRefs(t, destination); !maps.Equal(before, after) {
		t.Fatalf("pushing to a destination in sync changed %v to %v", before, after)
	}
}
