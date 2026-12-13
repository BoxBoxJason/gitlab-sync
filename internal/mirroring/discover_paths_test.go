package mirroring

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

func TestDiscoverGroupGoneBetweenPages(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleSource)

	server := &graphQLServer{answers: map[string]string{"group team@": teamPage1, "group team@c1": `{"data": {"group": null, "pages": null}}`}}
	mux.HandleFunc("/api/graphql", server.handle(t))

	_, err := instance.discover(map[string]struct{}{}, map[string]struct{}{"team": {}})
	if !errors.Is(err, errGraphQL) {
		t.Errorf("discover of a group gone after its first page = %v, want a GraphQL error (partial pages)", err)
	}
}

func TestDiscoverProjectsArchivedByInstanceSize(t *testing.T) {
	t.Parallel()

	// A small instance leaves out the archived projects as its REST listing does;
	// a big one reads them as GetProject does.
	tests := map[string]struct {
		archived            string
		notAimedForDeletion bool
	}{
		InstanceSizeSmall: {archived: "EXCLUDE", notAimedForDeletion: true},
		InstanceSizeBig:   {archived: "INCLUDE", notAimedForDeletion: false},
	}

	for size, want := range tests {
		t.Run(size, func(t *testing.T) {
			t.Parallel()

			mux, instance := setupEmptyTestServer(t, RoleSource)
			instance.InstanceSize = size

			var variables map[string]any

			mux.HandleFunc("/api/graphql", func(w http.ResponseWriter, r *http.Request) {
				var query gitlab.GraphQLQuery
				if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
					t.Error(err)
				}

				variables = query.Variables
				writeJSONResponse(w, http.StatusOK, alonePage)
			})

			found := &discovery{groups: map[string]*gitlab.Group{}, projects: map[string]*gitlab.Project{}}
			if err := instance.discoverProjects([]string{"else/app"}, found); err != nil {
				t.Fatalf("discoverProjects: %v", err)
			}

			if variables["archived"] != want.archived || variables["notAimedForDeletion"] != want.notAimedForDeletion {
				t.Errorf("variables = %v, want archived %s and notAimedForDeletion %t", variables, want.archived, want.notAimedForDeletion)
			}

			if found.projects["else/app"] == nil {
				t.Error("project else/app was not found")
			}
		})
	}
}
