//proof:target internal/mirroring

package mirroring

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// flakyRules serves the branch protection rules of any project, by "project/rule". It may refuse a request, apply it
// and fail, or fail without applying it, by answering an error or by dropping the connection.
type flakyRules struct {
	force  map[string]bool
	opens  int
	random *rand.Rand
	mu     sync.Mutex
}

func (s *flakyRules) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()

	key := r.PathValue("project") + "/" + r.PathValue("rule")
	outcome, delay := s.random.IntN(10), time.Duration(s.random.IntN(300))*time.Microsecond
	status := http.StatusOK

	switch outcome {
	case 0:
		status = http.StatusForbidden
	case 1, 2:
		status = http.StatusBadGateway
	case 3, 4:
		status = 0
	default:
	}

	if r.Method == http.MethodPatch {
		var body struct {
			AllowForcePush bool `json:"allow_force_push"`
		}

		err := json.NewDecoder(r.Body).Decode(&body)

		// The even failures without a refusal come after the change was made.
		if err == nil && status != http.StatusForbidden && (status == http.StatusOK || outcome%2 == 0) {
			s.force[key] = body.AllowForcePush
		}

		if body.AllowForcePush {
			s.opens++
		}
	}

	answer := fmt.Sprintf(`{"name": "rule", "allow_force_push": %t}`, s.force[key])
	s.mu.Unlock()
	time.Sleep(delay)

	if status == 0 {
		panic(http.ErrAbortHandler)
	}

	writeJSONResponse(w, status, answer)
}

// TestProofSettingsAreRestored has projects open, push and restore their rules concurrently against a server that
// fails at random, interrupted in most runs. In the end, every rule that allows force pushes is named by an error
// restoreProject returned. In an interrupted run, the error of interrupt alone names them all, and none opened after it.
func TestProofSettingsAreRestored(t *testing.T) {
	t.Parallel()

	const projects, rules = 4, 2

	random := rand.New(rand.NewPCG(47, 48))
	server := &flakyRules{random: rand.New(rand.NewPCG(49, 50))}
	mux, instance := setupEmptyTestServer(t, RoleDestination)
	mux.Handle("/api/v4/projects/{project}/protected_branches/{rule}", server)

	leftOpen := 0

	for run := range 300 {
		server.mu.Lock()
		server.force, server.opens = map[string]bool{}, 0
		server.mu.Unlock()

		opened := &openedProtections{destination: instance, rules: map[openedRule]struct{}{}}

		var (
			tasks    sync.WaitGroup
			errsMu   sync.Mutex
			reported strings.Builder
			// interrupted drops the errors that come after the one of the interruption.
			interrupted bool
		)

		report := func(err error) {
			errsMu.Lock()
			defer errsMu.Unlock()

			if err != nil && !interrupted {
				reported.WriteString(err.Error() + "\n")
			}
		}

		for id := range int64(projects) {
			project := &gitlab.Project{ID: id, PathWithNamespace: fmt.Sprintf("group/project%d", id)}
			start, push := time.Duration(random.IntN(500))*time.Microsecond, time.Duration(random.IntN(500))*time.Microsecond

			tasks.Go(func() {
				time.Sleep(start)

				for rule := range rules {
					_ = opened.open(project, fmt.Sprintf("rule%d", rule))
				}

				time.Sleep(push)
				report(opened.restoreProject(project))
			})
		}

		opensAtInterruption := -1

		if run%4 > 0 {
			time.Sleep(time.Duration(random.IntN(2500)) * time.Microsecond)

			// The process exits once this error is reported: the ones of the projects may be lost.
			interruption := opened.interrupt()

			errsMu.Lock()
			reported.Reset()

			if interruption != nil {
				reported.WriteString(interruption.Error())
			}

			interrupted = true
			errsMu.Unlock()

			server.mu.Lock()
			opensAtInterruption = server.opens
			server.mu.Unlock()
		}

		tasks.Wait()

		server.mu.Lock()

		for key, force := range server.force {
			project, rule, _ := strings.Cut(key, "/")
			if !force {
				continue
			}

			leftOpen++

			if !strings.Contains(reported.String(), fmt.Sprintf("the protected branch %s of group/project%s,", rule, project)) {
				t.Errorf("run %d: %s of project %s still allows force pushes, reported: %s", run, rule, project, reported.String())
			}
		}

		if opensAtInterruption >= 0 && server.opens != opensAtInterruption {
			t.Errorf("run %d: a rule was opened after the interruption", run)
		}

		server.mu.Unlock()

		if len(opened.rules) > 0 {
			t.Errorf("run %d: rules left to restore: %v", run, opened.rules)
		}
	}

	if leftOpen == 0 {
		t.Fatal("no restoration failed")
	}
}
