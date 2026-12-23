package helpers

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

var errGate = errors.New("gate error")

// fakeGate records the calls of a push, and the refs of the destination when it was restored.
type fakeGate struct {
	openErr, restoreErr, deleteErr error
	onRestore                      func()
	opened                         []BranchRewrites
	withheld, deleted              []string
	restored                       int
}

func (g *fakeGate) Open(rewrites BranchRewrites) ([]string, error) {
	g.opened = append(g.opened, rewrites)

	return g.withheld, g.openErr
}

func (g *fakeGate) Delete(branches []string) error {
	g.deleted = append(g.deleted, branches...)

	return g.deleteErr
}

func (g *fakeGate) Restore() error {
	g.restored++

	if g.onRestore != nil {
		g.onRestore()
	}

	return g.restoreErr
}

// commitOn stores a commit with the given parents and an empty tree, and returns its hash.
func commitOn(t *testing.T, repo *git.Repository, message string, parents ...plumbing.Hash) plumbing.Hash {
	t.Helper()

	store := func(encode func(plumbing.EncodedObject) error) plumbing.Hash {
		encoded := repo.Storer.NewEncodedObject()

		err := encode(encoded)
		if err != nil {
			t.Fatal(err)
		}

		hash, err := repo.Storer.SetEncodedObject(encoded)
		if err != nil {
			t.Fatal(err)
		}

		return hash
	}

	tree := store((&object.Tree{}).Encode)
	author := object.Signature{Name: "test", Email: "test@example.com", When: time.Unix(0, 0)}
	commit := &object.Commit{Author: author, Committer: author, Message: message, TreeHash: tree, ParentHashes: parents}

	return store(commit.Encode)
}

// divergeRepos creates a source and a destination whose branches are unchanged, forwarded, rewound, diverged, stale
// and new, with the default branch of the destination stale too.
func divergeRepos(t *testing.T, sourceDir, destinationDir string) {
	t.Helper()

	source, err := git.PlainInit(sourceDir, true)
	if err != nil {
		t.Fatal(err)
	}

	destination, err := git.PlainInit(destinationDir, true)
	if err != nil {
		t.Fatal(err)
	}

	// The same content makes the same hash on both sides.
	base := commitOn(t, source, "base")
	commitOn(t, destination, "base")

	next := commitOn(t, source, "next", base)
	commitOn(t, destination, "next", base)

	for name, hash := range map[string]plumbing.Hash{"same": base, "forwarded": next, "rewound": base, "diverged": next, "new": base} {
		setRef(t, source, "refs/heads/"+name, hash)
	}

	local := commitOn(t, destination, "destination only", base)
	for name, hash := range map[string]plumbing.Hash{"same": base, "forwarded": base, "rewound": next, "diverged": local, "stale/one": base, "master": base} {
		setRef(t, destination, "refs/heads/"+name, hash)
	}

	setRef(t, destination, "refs/tags/stale-tag", base)
}

// TestMirrorRepoOpensGate checks which branches the gate is asked to open, and that it is restored after the push.
func TestMirrorRepoOpensGate(t *testing.T) {
	t.Parallel()

	for name, keep := range map[string]bool{"stale refs deleted": false, "stale refs kept": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			sourceDir, destinationDir := filepath.Join(t.TempDir(), "source.git"), filepath.Join(t.TempDir(), "destination.git")
			divergeRepos(t, sourceDir, destinationDir)

			gate := &fakeGate{onRestore: func() { assertRef(t, destinationDir, "refs/heads/new", true) }}
			if !keep {
				gate.withheld = []string{"stale/one"}
			}

			err := MirrorRepo(nil, fileScheme+sourceDir, fileScheme+destinationDir, nil, nil, MirrorPushOptions{Gate: gate, KeepStaleRefs: keep}, nil)
			if err != nil {
				t.Fatalf("MirrorRepo failed: %v", err)
			}

			if len(gate.opened) != 1 || gate.restored != 1 {
				t.Fatalf("opened %d times and restored %d times, want once each", len(gate.opened), gate.restored)
			}

			overwritten := slices.Sorted(slices.Values(gate.opened[0].Overwritten))
			if want := []string{"diverged", "rewound"}; !slices.Equal(overwritten, want) {
				t.Errorf("overwritten = %v, want %v", overwritten, want)
			}

			var want []string
			if !keep {
				want = []string{"stale/one"}
			}

			if got := gate.opened[0].Deleted; !slices.Equal(got, want) {
				t.Errorf("deleted = %v, want %v", got, want)
			}

			// The push leaves the withheld branch to the gate, and still deletes the other stale refs.
			if !slices.Equal(gate.deleted, want) {
				t.Errorf("deleted through the gate = %v, want %v", gate.deleted, want)
			}

			assertRef(t, destinationDir, "refs/heads/stale/one", true)
			assertRef(t, destinationDir, "refs/tags/stale-tag", keep)
		})
	}
}

// TestMirrorRepoLeavesGateClosed checks that a push that rewrites no branch does not open the gate.
func TestMirrorRepoLeavesGateClosed(t *testing.T) {
	t.Parallel()

	sourceDir := filepath.Join(t.TempDir(), "source.git")
	seedBareRepo(t, sourceDir)

	source, err := git.PlainOpen(sourceDir)
	if err != nil {
		t.Fatal(err)
	}

	head, err := source.Head()
	if err != nil {
		t.Fatal(err)
	}

	destinationDir := filepath.Join(t.TempDir(), "destination.git")

	_, err = git.PlainInit(destinationDir, true)
	if err != nil {
		t.Fatal(err)
	}

	gate := &fakeGate{}

	for _, step := range []string{"empty destination", "fast forward"} {
		err = MirrorRepo(nil, fileScheme+sourceDir, fileScheme+destinationDir, nil, nil, MirrorPushOptions{Gate: gate}, nil)
		if err != nil {
			t.Fatalf("%s: MirrorRepo failed: %v", step, err)
		}

		setRef(t, source, head.Name().String(), commitOn(t, source, "next", head.Hash()))
	}

	if len(gate.opened) > 0 || gate.restored > 0 {
		t.Errorf("opened for %v and restored %d times, want neither", gate.opened, gate.restored)
	}
}

// TestPushThroughGateErrors checks that the gate is restored whatever fails, and which failures are returned.
func TestPushThroughGateErrors(t *testing.T) {
	t.Parallel()

	errPush, errRestore, errDelete := errors.New("push error"), errors.New("restore error"), errors.New("delete error")

	tests := []struct {
		open, push, restore, del error
		name                     string
		wantOpen, wantPushReport bool
	}{
		{name: "push fails", push: errPush, wantPushReport: true},
		{name: "opening and push fail", open: errGate, push: errPush, wantOpen: true, wantPushReport: true},
		{name: "opening fails, the push does not", open: errGate},
		{name: "restoring fails", restore: errRestore},
		{name: "deleting fails", del: errDelete},
		{name: "everything fails", open: errGate, push: errPush, restore: errRestore, wantOpen: true, wantPushReport: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sourceDir, destinationDir := filepath.Join(t.TempDir(), "source.git"), filepath.Join(t.TempDir(), "destination.git")
			divergeRepos(t, sourceDir, destinationDir)

			source, err := git.PlainOpen(sourceDir)
			if err != nil {
				t.Fatal(err)
			}

			remote, err := source.CreateRemoteAnonymous(&config.RemoteConfig{Name: "anonymous", URLs: []string{fileScheme + destinationDir}})
			if err != nil {
				t.Fatal(err)
			}

			gate := &fakeGate{openErr: tt.open, restoreErr: tt.restore, deleteErr: tt.del, withheld: []string{"stale/one"}}
			err = MirrorPushOptions{Gate: gate}.pushThroughGate(source, remote, nil, func([]string) error { return tt.push })

			if gate.restored != 1 {
				t.Errorf("restored %d times, want once", gate.restored)
			}

			if deleted := len(gate.deleted) > 0; deleted != (tt.push == nil) {
				t.Errorf("withheld branches deleted: %t, with the push error %v", deleted, tt.push)
			}

			if errors.Is(err, errGate) != tt.wantOpen || errors.Is(err, errPush) != tt.wantPushReport || errors.Is(err, errRestore) != (tt.restore != nil) || errors.Is(err, errDelete) != (tt.del != nil) {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestBlocksHeldRef(t *testing.T) {
	t.Parallel()

	held := map[plumbing.ReferenceName]struct{}{"refs/heads/release/1": {}, "refs/heads/dev": {}, "refs/tags/v1": {}}
	parents := parentNames(held)

	for name, want := range map[plumbing.ReferenceName]bool{
		"refs/heads/release":   true,
		"refs/heads/dev/a/b":   true,
		"refs/heads/release/2": false,
		"refs/heads/rel":       false,
		"refs/heads/dev2":      false,
		"refs/heads/v1/a":      false,
	} {
		if got := blocksHeldRef(name, held, parents); got != want {
			t.Errorf("blocksHeldRef(%s) = %t, want %t", name, got, want)
		}
	}
}
