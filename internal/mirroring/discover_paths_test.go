package mirroring

import (
	"errors"
	"testing"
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
