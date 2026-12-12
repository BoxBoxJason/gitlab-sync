package mirroring

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

func TestParseGlobalID(t *testing.T) {
	t.Parallel()

	id, err := parseGlobalID("gid://gitlab/Project/42")
	if err != nil || id != 42 {
		t.Errorf("parseGlobalID = %d, %v; want 42", id, err)
	}

	for _, invalid := range []string{"", "gid://gitlab/Project", "gid://gitlab/Project/x"} {
		if _, err = parseGlobalID(invalid); err == nil {
			t.Errorf("parseGlobalID(%q) succeeded, want an error", invalid)
		}
	}
}

func TestGraphQLProjectConversion(t *testing.T) {
	t.Parallel()

	description, avatar, rootRef := "A project", "https://gitlab.example.com/avatar.png", "main"

	full := graphQLProject{
		ID: "gid://gitlab/Project/7", FullPath: "team/app", Name: "App", Path: "app",
		Description: &description, Topics: []string{"go"}, Visibility: "internal", AvatarURL: &avatar,
		HTTPURLToRepo: "https://gitlab.example.com/team/app.git", WebURL: "https://gitlab.example.com/team/app",
		IsCatalogResource: true,
	}
	full.Repository = &graphQLRepository{RootRef: &rootRef}

	project, err := full.restProject()
	if err != nil {
		t.Fatalf("restProject: %v", err)
	}

	want := gitlab.Project{
		ID: 7, PathWithNamespace: "team/app", Name: "App", Path: "app", Description: description,
		Topics: []string{"go"}, Visibility: gitlab.InternalVisibility, AvatarURL: avatar,
		HTTPURLToRepo: full.HTTPURLToRepo, WebURL: full.WebURL, CICDCatalogEnabled: true, DefaultBranch: "main",
	}
	if project.ID != want.ID || project.PathWithNamespace != want.PathWithNamespace || project.Name != want.Name ||
		project.Path != want.Path || project.Description != want.Description || !slices.Equal(project.Topics, want.Topics) ||
		project.Visibility != want.Visibility || project.AvatarURL != want.AvatarURL || project.HTTPURLToRepo != want.HTTPURLToRepo ||
		project.WebURL != want.WebURL || project.CICDCatalogEnabled != want.CICDCatalogEnabled || project.DefaultBranch != want.DefaultBranch {
		t.Errorf("restProject = %+v, want %+v", project, want)
	}

	// An empty repository has no default branch; absent values are empty, as REST reports them.
	empty := graphQLProject{ID: "gid://gitlab/Project/8", Repository: &graphQLRepository{}}

	project, err = empty.restProject()
	if err != nil {
		t.Fatalf("restProject: %v", err)
	}

	if project.DefaultBranch != "" || project.Description != "" || project.AvatarURL != "" || project.Topics == nil {
		t.Errorf("restProject of an empty project = %+v, want empty values and no default branch", project)
	}
}

func TestGroupFilters(t *testing.T) {
	t.Parallel()

	filters := map[string]struct{}{"team": {}, "team/sub": {}, "other/deep/group": {}, "team-other": {}}

	if got, want := rootGroupFilters(filters), []string{"other/deep/group", "team", "team-other"}; !slices.Equal(got, want) {
		t.Errorf("rootGroupFilters = %v, want %v", got, want)
	}

	tests := map[string]string{
		"team":               "team",
		"team/app":           "team",
		"team/sub/app":       "team/sub",
		"team/subway/app":    "team",
		"team-other/app":     "team-other",
		"other/deep/group/x": "other/deep/group",
		"other/deep":         "",
		"elsewhere/app":      "",
	}

	for path, want := range tests {
		if got, _ := closestGroupFilter(path, filters); got != want {
			t.Errorf("closestGroupFilter(%q) = %q, want %q", path, got, want)
		}
	}
}

// graphQLServer answers the GraphQL queries of the discovery from canned
// answers, keyed by a fragment of the query and the page cursor.
type graphQLServer struct {
	answers map[string]string
	queries atomic.Int64
}

func (s *graphQLServer) handle(t *testing.T) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w)

			return
		}

		s.queries.Add(1)

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)

			return
		}

		var query gitlab.GraphQLQuery
		if err = json.Unmarshal(body, &query); err != nil {
			t.Error(err)

			return
		}

		key := "projects(fullPaths"
		if strings.Contains(query.Query, "group(fullPath") {
			key = fmt.Sprintf("group %v@%v", query.Variables["fullPath"], helpers.Deref(nilIfMissing(query.Variables["projectsAfter"]), ""))
		}

		answer, ok := s.answers[key]
		if !ok {
			t.Errorf("unexpected GraphQL query %q", key)
		}

		writeJSONResponse(w, http.StatusOK, answer)
	}
}

const (
	teamPage1 = `{"data": {"group": {"id": "gid://gitlab/Group/10", "fullPath": "team", "name": "Team", "path": "team", "visibility": "public", "webUrl": "https://src/groups/team"}, "pages": {
		"projects": {"pageInfo": {"hasNextPage": true, "endCursor": "c1"}, "nodes": [
			{"id": "gid://gitlab/Project/1", "fullPath": "team/one", "name": "one", "path": "one", "visibility": "public", "httpUrlToRepo": "https://src/team/one.git", "repository": {"rootRef": "main"}}]},
		"descendantGroups": {"pageInfo": {"hasNextPage": false}, "nodes": [
			{"id": "gid://gitlab/Group/11", "fullPath": "team/sub", "name": "sub", "path": "sub", "visibility": "public"}]}}}}`
	teamPage2 = `{"data": {"group": {"id": "gid://gitlab/Group/10", "fullPath": "team"}, "pages": {
		"projects": {"pageInfo": {"hasNextPage": false}, "nodes": [
			{"id": "gid://gitlab/Project/2", "fullPath": "team/sub/two", "name": "two", "path": "two", "visibility": "private", "httpUrlToRepo": "https://src/team/sub/two.git", "repository": {"rootRef": null}}]}}}}`
	alonePage = `{"data": {"projects": {"nodes": [
		{"id": "gid://gitlab/Project/3", "fullPath": "else/app", "name": "app", "path": "app", "visibility": "public", "httpUrlToRepo": "https://src/else/app.git", "isCatalogResource": true}]}}}`
)

func discoveryMapping() *mirrorcfg.MirrorMapping {
	return &mirrorcfg.MirrorMapping{
		Groups:   map[string]*mirrorcfg.MirroringOptions{"team": {DestinationPath: "copy/team", MirrorIssues: new(true)}},
		Projects: map[string]*mirrorcfg.MirroringOptions{"else/app": {DestinationPath: "copy/app"}},
	}
}

func TestFetchAllThroughGraphQL(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleSource)

	server := &graphQLServer{answers: map[string]string{"group team@": teamPage1, "group team@c1": teamPage2, "projects(fullPaths": alonePage}}
	mux.HandleFunc("/api/graphql", server.handle(t))
	mux.HandleFunc("/api/v4/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected REST request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	})

	mapping := discoveryMapping()
	instance.FetchAll(map[string]struct{}{"else/app": {}}, map[string]struct{}{"team": {}}, mapping)

	if !instance.discovery.withGraphQL {
		t.Error("the discovery did not go through GraphQL")
	}

	if got := server.queries.Load(); got != 3 {
		t.Errorf("GraphQL queries = %d, want 3 (2 pages of the group, 1 of projects)", got)
	}

	for _, path := range []string{"team/one", "team/sub/two", "else/app"} {
		if instance.GetProject(path) == nil {
			t.Errorf("project %s was not stored", path)
		}
	}

	for _, path := range []string{"team", "team/sub"} {
		if instance.GetGroup(path) == nil {
			t.Errorf("group %s was not stored", path)
		}
	}

	options, ok := mapping.GetProject("team/sub/two")
	if !ok || options.DestinationPath != "copy/team/sub/two" || !helpers.Deref(options.MirrorIssues, false) {
		t.Errorf("mapping of team/sub/two = %+v, want the options of team under copy/team/sub/two", options)
	}

	if !instance.GetProject("else/app").CICDCatalogEnabled || instance.GetProject("team/sub/two").DefaultBranch != "" {
		t.Error("the converted projects lost their catalog state or default branch")
	}
}

func TestFetchAllFallsBackToREST(t *testing.T) {
	t.Parallel()

	instance := setupTestServer(t, RoleDestination, InstanceSizeSmall)

	instance.FetchAll(map[string]struct{}{testProject.PathWithNamespace: {}}, map[string]struct{}{}, &mirrorcfg.MirrorMapping{})

	if instance.discovery.withGraphQL {
		t.Error("the discovery claims GraphQL, which the server does not serve")
	}

	if instance.GetProject(testProject.PathWithNamespace) == nil {
		t.Errorf("project %s was not found through the REST fallback", testProject.PathWithNamespace)
	}
}

func TestFetchAllFallsBackOnGraphQLErrors(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleSource)

	mux.HandleFunc("/api/graphql", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w)

			return
		}

		writeJSONResponse(w, http.StatusOK, `{"data": null, "errors": [{"message": "Field 'notAimedForDeletion' doesn't accept argument"}]}`)
	})

	listed := false

	mux.HandleFunc("/api/v4/projects", func(w http.ResponseWriter, r *http.Request) {
		if !requireGet(w, r) {
			return
		}

		listed = true

		writeJSONResponse(w, http.StatusOK, "["+testProjectString+"]")
	})
	mux.HandleFunc("/api/v4/groups", func(w http.ResponseWriter, r *http.Request) {
		if requireGet(w, r) {
			writeJSONResponse(w, http.StatusOK, "[]")
		}
	})

	instance.FetchAll(map[string]struct{}{testProject.PathWithNamespace: {}}, map[string]struct{}{}, &mirrorcfg.MirrorMapping{})

	if instance.discovery.withGraphQL || !listed || instance.GetProject(testProject.PathWithNamespace) == nil {
		t.Errorf("GraphQL errors did not fall back to the REST listing (graphql = %t, listed = %t)", instance.discovery.withGraphQL, listed)
	}
}

func TestDiscoveryReportsWhatTheSourceMisses(t *testing.T) { //nolint:paralleltest // reads the process-wide error tally
	t.Cleanup(helpers.ResetReported)
	helpers.ResetReported()

	mux, instance := setupEmptyTestServer(t, RoleSource)

	server := &graphQLServer{answers: map[string]string{"group gone@": `{"data": {"group": null, "pages": null}}`, "projects(fullPaths": `{"data": {"projects": {"nodes": []}}}`}}
	mux.HandleFunc("/api/graphql", server.handle(t))

	instance.FetchAll(map[string]struct{}{"else/gone": {}}, map[string]struct{}{"gone": {}}, &mirrorcfg.MirrorMapping{})

	if helpers.ExitCode() == 0 {
		t.Error("a mapped group and project missing from the source were not reported")
	}
}

// nilIfMissing returns a pointer to the string value, nil when it is not one.
func nilIfMissing(value any) *string {
	if text, ok := value.(string); ok {
		return &text
	}

	return nil
}
