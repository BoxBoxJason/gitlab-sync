//proof:target internal/mirroring

package mirroring

import (
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// inFlight counts the requests between their round trip and the end of their answer.
type inFlight struct {
	next      http.RoundTripper
	now, most *atomic.Int32
}

func (c *inFlight) RoundTrip(request *http.Request) (*http.Response, error) {
	now := c.now.Add(1)
	for most := c.most.Load(); now > most && !c.most.CompareAndSwap(most, now); most = c.most.Load() {
	}

	response, err := c.next.RoundTrip(request)
	if err != nil {
		c.now.Add(-1)

		return nil, err
	}

	response.Body = &slotReleasingBody{ReadCloser: response.Body, release: func() { c.now.Add(-1) }}

	return response, nil
}

// proofGit runs git in dir and returns its output.
func proofGit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)

	output, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}

	return strings.TrimSpace(string(output))
}

// TestProofNoDeadlock runs every kind of task at once, with one slot of each bound and the source and destination on
// one server: two mirrorings of one cached repository that overwrite a protected branch, two asset copies, two
// creations of missing groups, two API requests and an interruption. They all end, with one request in flight at most.
func TestProofNoDeadlock(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	newFakeGroupsAPI(t, mux)

	var opened atomic.Int32

	mux.HandleFunc("GET /api/v4/version", func(w http.ResponseWriter, _ *http.Request) { writeJSONResponse(w, http.StatusOK, `{}`) })
	mux.HandleFunc("GET /api/v4/projects/{id}/protected_branches", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONResponse(w, http.StatusOK, `[{"name": "main"}]`)
	})
	mux.HandleFunc("PATCH /api/v4/projects/{id}/protected_branches/main", func(w http.ResponseWriter, _ *http.Request) {
		opened.Add(1)
		writeJSONResponse(w, http.StatusOK, `{}`)
	})
	mux.HandleFunc("/api/v4/projects/{id}/packages/generic/{file...}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)

		writeJSONResponse(w, http.StatusOK, `{}`)
	})

	var now, most atomic.Int32

	slots := make(chan struct{}, 1)
	instances := map[string]*GitlabInstance{}

	for _, role := range []string{RoleSource, RoleDestination} {
		instance, err := buildGitlabInstance(&GitlabInstanceOpts{GitlabURL: server.URL, GitlabToken: "token", Role: role, apiSlots: slots, APIConcurrency: 1, GitConcurrency: 1})
		if err != nil {
			t.Fatal(err)
		}

		limited, ok := instance.Gitlab.HTTPClient().Transport.(*limitedTransport)
		if !ok {
			t.Fatal("the API requests are not bounded")
		}

		limited.next = &inFlight{next: limited.next, now: &now, most: &most}
		instance.assetTransfers = make(chan struct{}, 1)
		instances[role] = instance
	}

	source, destination := instances[RoleSource], instances[RoleDestination]

	cache, err := helpers.NewGitCache(filepath.Join(t.TempDir(), "cache"), 0)
	if err != nil {
		t.Fatal(err)
	}

	destination.GitCache = cache

	repository := t.TempDir()
	proofGit(t, repository, "init", "-q", "--bare")
	tree := proofGit(t, repository, "mktree", "--missing")
	kept, dropped := proofGit(t, repository, "commit-tree", "-m", "kept", tree), proofGit(t, repository, "commit-tree", "-m", "dropped", tree)
	proofGit(t, repository, "update-ref", "refs/heads/main", kept)

	sourceProject := &gitlab.Project{ID: 1, PathWithNamespace: "source/project", HTTPURLToRepo: "file://" + repository}
	targets := []*gitlab.Project{}

	for id := range int64(2) {
		target := t.TempDir()
		proofGit(t, target, "clone", "-q", "--bare", repository, ".")
		proofGit(t, repository, "push", "-q", target, dropped+":refs/heads/dropped")
		targets = append(targets, &gitlab.Project{ID: 2 + id, PathWithNamespace: fmt.Sprintf("destination/project%d", id), HTTPURLToRepo: "file://" + target})
	}

	random := rand.New(rand.NewPCG(55, 56))

	for run := range 40 {
		for _, target := range targets {
			proofGit(t, strings.TrimPrefix(target.HTTPURLToRepo, "file://"), "update-ref", "refs/heads/main", dropped)
		}

		destination.protections = &openedProtections{destination: destination, rules: map[openedRule]struct{}{}}
		plan := &releaseAssetPlan{
			Kind: releaseAssetGenericPackage, SourceURL: mustParseURL(t, server.URL), SourceProject: sourceProject,
			Package: genericPackageFile{ProjectID: "1", Name: "app", Version: "1", FileName: "app"},
		}

		// The mirrorings take longer to reach the protections than the other tasks to end.
		interruption := time.Duration(random.IntN(80)) * time.Millisecond
		tasks := []func() error{func() error {
			time.Sleep(interruption)

			return destination.protections.interrupt()
		}}

		for index, target := range targets {
			tasks = append(tasks,
				func() error {
					return destination.MirrorProjectGit(source, sourceProject, target, &mirrorcfg.MirroringOptions{})
				},
				func() error {
					_, err := destination.copyReleaseAssetFile(source, target, plan)

					return err
				},
				func() error {
					_, err := destination.EnsureParentNamespaceID(fmt.Sprintf("run%d/sub%d/project", run, index), gitlab.PrivateVisibility)

					return err
				},
				func() error {
					_, _, err := source.Gitlab.Version.GetVersion()

					return err
				},
			)
		}

		runProofTasks(t, random, run, tasks)

		for _, target := range targets {
			if head := proofGit(t, strings.TrimPrefix(target.HTTPURLToRepo, "file://"), "rev-parse", "refs/heads/main"); head != kept {
				t.Fatalf("run %d: %s was not mirrored", run, target.PathWithNamespace)
			}
		}
	}

	if most.Load() != 1 {
		t.Errorf("%d requests in flight at once", most.Load())
	}

	if opened.Load() == 0 {
		t.Error("no protected branch was opened")
	}
}

// runProofTasks starts the tasks after random delays, and fails with the stacks of all goroutines when they do not end.
func runProofTasks(t *testing.T, random *rand.Rand, run int, tasks []func() error) {
	t.Helper()

	var running sync.WaitGroup

	for _, task := range tasks {
		delay := time.Duration(random.IntN(8000)) * time.Microsecond

		running.Go(func() {
			time.Sleep(delay)

			if err := task(); err != nil {
				t.Errorf("run %d: %v", run, err)
			}
		})
	}

	done := make(chan struct{})

	go func() {
		running.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Minute):
		stacks := make([]byte, 1<<20)
		t.Fatalf("run %d: the tasks are deadlocked\n%s", run, stacks[:runtime.Stack(stacks, true)])
	}

	if t.Failed() {
		t.FailNow()
	}
}
