package helpers

import (
	"os/exec"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	options := []string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}

	out, err := exec.CommandContext(t.Context(), "git", append(options, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return string(out)
}

func TestSourceWithOnlyHiddenRefsIsNotMirrored(t *testing.T) {
	t.Parallel()

	source, destination := t.TempDir(), t.TempDir()
	runGit(t, source, "init", "-q")
	runGit(t, source, "commit", "-q", "--allow-empty", "-m", "c")
	runGit(t, source, "branch", "feature")
	runGit(t, destination, "init", "-q", "--bare")

	mirror := func() error {
		return MirrorRepo(nil, "file://"+source, "file://"+destination, nil, nil, MirrorPushOptions{}, nil)
	}

	err := mirror()
	if err != nil {
		t.Fatal(err)
	}

	runGit(t, source, "update-ref", "refs/merge-requests/1/head", "HEAD")
	runGit(t, source, "checkout", "-q", "--detach")
	runGit(t, source, "branch", "-q", "-D", "main", "feature")

	err = mirror()
	if err == nil {
		t.Error("a source without branches was mirrored")
	}

	refs := runGit(t, destination, "for-each-ref", "--format=%(refname)")
	if !strings.Contains(refs, "refs/heads/feature") {
		t.Errorf("destination refs left: %q", refs)
	}
}
