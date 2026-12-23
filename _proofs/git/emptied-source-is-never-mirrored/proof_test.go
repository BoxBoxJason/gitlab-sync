//proof:target pkg/helpers

package helpers

import (
	"errors"
	"maps"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// TestProofEmptiedSourceIsNeverMirrored pushes a repository holding each subset of a branch, a tag, a note and a ref
// GitLab hides. Without the branch and the tag the push is refused and the destination keeps its refs.
func TestProofEmptiedSourceIsNeverMirrored(t *testing.T) {
	t.Parallel()

	names := []string{"refs/heads/main", "refs/tags/v1", "refs/notes/commits", "refs/merge-requests/1/head"}

	for subset := range 1 << len(names) {
		sourceDir, destinationDir := t.TempDir(), t.TempDir()

		source, err := git.PlainInit(sourceDir, true)
		if err != nil {
			t.Fatal(err)
		}

		destination, err := git.PlainInit(destinationDir, true)
		if err != nil {
			t.Fatal(err)
		}

		base := commitOn(t, source, "base")

		for index, name := range names {
			if subset&(1<<index) != 0 {
				setRef(t, source, name, base)
			}
		}

		setRef(t, destination, "refs/heads/old", commitOn(t, destination, "old"))

		refs := func() map[plumbing.ReferenceName]struct{} {
			held, err := localRefNames(destination)
			if err != nil {
				t.Fatal(err)
			}

			return held
		}
		before := refs()

		push := map[string]func() error{
			"pushMirror": func() error {
				return pushMirror(source, sourceDir, fileScheme+destinationDir, nil, MirrorPushOptions{})
			},
			"MirrorRepo": func() error {
				return MirrorRepo(nil, fileScheme+sourceDir, fileScheme+destinationDir, nil, nil, MirrorPushOptions{}, nil)
			},
		}
		for _, name := range []string{"pushMirror", "MirrorRepo"} {
			err = push[name]()

			if emptied := subset&0b11 == 0; !emptied {
				if err != nil {
					t.Fatalf("%s of subset %04b: %v", name, subset, err)
				}

				continue
			}

			if !errors.Is(err, transport.ErrEmptyRemoteRepository) {
				t.Fatalf("%s of subset %04b was not refused: %v", name, subset, err)
			}

			if after := refs(); !maps.Equal(before, after) {
				t.Fatalf("%s of subset %04b left %v, want %v", name, subset, after, before)
			}
		}
	}
}
