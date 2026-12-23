package mirroring

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// protectedProject is testProject on a server that holds its branch protection rules.
type protectedProject struct {
	// rules maps the name of a rule to its "allowed to force push" setting.
	rules map[string]bool
	// answers maps "PATCH rule" to the statuses of its next answers, 200 once there are none left.
	answers map[string][]int
	// requests lists the changes asked for.
	requests []string
	mu       sync.Mutex
}

func serveProtectedProject(t *testing.T, rules map[string]bool) (*protectedProject, *GitlabInstance) {
	t.Helper()

	mux, instance := setupEmptyTestServer(t, RoleDestination)
	instance.protections = &openedProtections{destination: instance, rules: make(map[openedRule]struct{})}

	served := &protectedProject{rules: rules, answers: make(map[string][]int)}
	prefix := fmt.Sprintf("/api/v4/projects/%d", testProject.ID)

	// One rule per page: they must all be read.
	mux.HandleFunc("GET "+prefix+"/protected_branches", func(w http.ResponseWriter, r *http.Request) {
		served.mu.Lock()
		defer served.mu.Unlock()

		names := slices.Sorted(maps.Keys(served.rules))

		page, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil {
			t.Errorf("unexpected page: %v", err)
		}

		if page < len(names) {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		}

		if page > len(names) {
			writeJSONResponse(w, http.StatusOK, `[]`)

			return
		}

		writeJSONResponse(w, http.StatusOK, fmt.Sprintf(`[{"name": %q, "allow_force_push": %t}]`, names[page-1], served.rules[names[page-1]]))
	})
	mux.HandleFunc("GET "+prefix+"/protected_branches/{rule}", func(w http.ResponseWriter, r *http.Request) {
		served.mu.Lock()
		defer served.mu.Unlock()

		allowed, known := served.rules[r.PathValue("rule")]
		if !known {
			writeJSONResponse(w, http.StatusNotFound, `{"message": "404 Not found"}`)

			return
		}

		writeJSONResponse(w, http.StatusOK, fmt.Sprintf(`{"name": %q, "allow_force_push": %t}`, r.PathValue("rule"), allowed))
	})
	mux.HandleFunc("PATCH "+prefix+"/protected_branches/{rule}", func(w http.ResponseWriter, r *http.Request) {
		served.mu.Lock()
		defer served.mu.Unlock()

		var body map[string]bool

		err := json.NewDecoder(r.Body).Decode(&body)
		if err != nil || len(body) != 1 {
			t.Errorf("the change holds more than the force push setting: %v (%v)", body, err)
		}

		rule := r.PathValue("rule")
		request := fmt.Sprintf("%s %t", rule, body["allow_force_push"])
		served.requests = append(served.requests, request)

		if statuses := served.answers[request]; len(statuses) > 0 {
			served.answers[request] = statuses[1:]

			// A server error may come after the change was made.
			if statuses[0] >= http.StatusInternalServerError {
				served.rules[rule] = body["allow_force_push"]
			}

			writeJSONResponse(w, statuses[0], `{"message": "refused"}`)

			return
		}

		served.rules[rule] = body["allow_force_push"]

		writeJSONResponse(w, http.StatusOK, `{}`)
	})
	mux.HandleFunc("DELETE "+prefix+"/repository/branches/{branch}", func(w http.ResponseWriter, r *http.Request) {
		served.mu.Lock()
		defer served.mu.Unlock()

		served.requests = append(served.requests, "delete "+r.PathValue("branch"))

		w.WriteHeader(http.StatusNoContent)
	})

	return served, instance
}

func (p *protectedProject) check(t *testing.T, requests []string, rules map[string]bool) {
	t.Helper()

	p.mu.Lock()
	defer p.mu.Unlock()

	if !slices.Equal(p.requests, requests) {
		t.Errorf("requests = %v, want %v", p.requests, requests)
	}

	if !maps.Equal(p.rules, rules) {
		t.Errorf("rules = %v, want %v", p.rules, rules)
	}
}

func TestRuleMatches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		rule, branch string
		want         bool
	}{
		{"main", "main", true},
		{"main", "main2", false},
		{"main", "Main", false},
		{"release/*", "release/1/2", true},
		{"release/*", "release", false},
		{"*-stable", "1-0-stable", true},
		{"r*l*1", "rel/1", true},
		{"*", "anything", true},
		{"v1.0", "v1x0", false},
		{"v1.*", "v1.2", true},
	}

	for _, tt := range tests {
		if got := ruleMatches(tt.rule, tt.branch); got != tt.want {
			t.Errorf("ruleMatches(%q, %q) = %t, want %t", tt.rule, tt.branch, got, tt.want)
		}
	}
}

func TestBranchGate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		rules          map[string]bool
		answers        map[string][]int
		name           string
		rewrites       helpers.BranchRewrites
		opening        []string
		restoring      []string
		withheld       []string
		wantErr        bool
		wantRestoreErr bool
	}{
		{
			name:     "unprotected branches",
			rules:    map[string]bool{"main": false},
			rewrites: helpers.BranchRewrites{Overwritten: []string{"dev"}, Deleted: []string{"old"}},
		},
		{
			name:      "only the rule of the overwritten branch",
			rules:     map[string]bool{"main": false, "dev": false},
			rewrites:  helpers.BranchRewrites{Overwritten: []string{"main"}},
			opening:   []string{"main true"},
			restoring: []string{"main false"},
		},
		{
			name:     "force pushes already allowed by one rule",
			rules:    map[string]bool{"main": false, "ma*": true},
			rewrites: helpers.BranchRewrites{Overwritten: []string{"main"}},
		},
		{
			name:      "one rule opened for several branches",
			rules:     map[string]bool{"release/*": false, "*": false},
			rewrites:  helpers.BranchRewrites{Overwritten: []string{"release/1", "release/2"}},
			opening:   []string{"release/* true"},
			restoring: []string{"release/* false"},
		},
		{
			name:      "next rule when the first cannot be changed",
			rules:     map[string]bool{"main": false, "ma*": false},
			answers:   map[string][]int{"main true": {http.StatusNotFound}},
			rewrites:  helpers.BranchRewrites{Overwritten: []string{"main"}},
			opening:   []string{"main true", "ma* true"},
			restoring: []string{"ma* false"},
		},
		{
			name:     "stale protected branch",
			rules:    map[string]bool{"old/*": false},
			rewrites: helpers.BranchRewrites{Deleted: []string{"old/1", "other"}},
			withheld: []string{"old/1"},
		},
		{
			name:     "only the blocking branch deleted before the push",
			rules:    map[string]bool{"old": false, "release": false},
			rewrites: helpers.BranchRewrites{Deleted: []string{"old", "release", "topic"}, Blocking: []string{"release", "topic"}},
			opening:  []string{"delete release"},
			withheld: []string{"old"},
		},
		{
			name:     "nothing deleted when a branch cannot be opened",
			rules:    map[string]bool{"main": false, "old": false},
			answers:  map[string][]int{"main true": {http.StatusForbidden}},
			rewrites: helpers.BranchRewrites{Overwritten: []string{"main"}, Deleted: []string{"old"}, Blocking: []string{"old"}},
			opening:  []string{"main true"},
			withheld: []string{"old"},
			wantErr:  true,
		},
		{
			name:      "restored when the opening got no clear answer",
			rules:     map[string]bool{"main": false},
			answers:   map[string][]int{"main true": {http.StatusInternalServerError}},
			rewrites:  helpers.BranchRewrites{Overwritten: []string{"main"}},
			opening:   []string{"main true"},
			restoring: []string{"main false"},
			wantErr:   true,
		},
		{
			name:           "failed restoration",
			rules:          map[string]bool{"main": false},
			answers:        map[string][]int{"main false": {http.StatusForbidden}},
			rewrites:       helpers.BranchRewrites{Overwritten: []string{"main"}},
			opening:        []string{"main true"},
			restoring:      []string{"main false"},
			wantRestoreErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			before := maps.Clone(tt.rules)
			served, instance := serveProtectedProject(t, tt.rules)
			maps.Copy(served.answers, tt.answers)

			gate := &branchGate{destination: instance, project: testProject}

			withheld, err := gate.Open(tt.rewrites)
			if (err != nil) != tt.wantErr {
				t.Errorf("Open() error = %v, want an error: %t", err, tt.wantErr)
			}

			if !slices.Equal(withheld, tt.withheld) {
				t.Errorf("withheld = %v, want %v", withheld, tt.withheld)
			}

			err = gate.Restore()
			if (err != nil) != tt.wantRestoreErr {
				t.Errorf("Restore() error = %v, want an error: %t", err, tt.wantRestoreErr)
			}

			if tt.wantRestoreErr {
				if helpers.SeverityOf(err) != helpers.SeverityBlocking || !strings.Contains(err.Error(), "main") {
					t.Errorf("want a blocking error naming the branch, got: %v", err)
				}

				before["main"] = true
			}

			served.check(t, slices.Concat(tt.opening, tt.restoring), before)
		})
	}
}

func TestBranchGateDelete(t *testing.T) {
	t.Parallel()

	served, instance := serveProtectedProject(t, map[string]bool{"old/*": false})
	gate := &branchGate{destination: instance, project: testProject}

	err := gate.Delete([]string{"old/1", "old/2"})
	if err != nil {
		t.Errorf("Delete() error = %v", err)
	}

	served.check(t, []string{"delete old/1", "delete old/2"}, map[string]bool{"old/*": false})
}
