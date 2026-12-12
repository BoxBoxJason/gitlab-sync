package mirroring

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

func TestOwnedBy(t *testing.T) {
	t.Parallel()

	instance := &GitlabInstance{UserID: 7}

	owners := &membersPage{Nodes: []member{{User: nil}, {User: &memberUser{ID: "gid://gitlab/User/70"}}}}
	if instance.ownedBy(owners) {
		t.Error("user 7 owns a namespace owned by user 70")
	}

	owners.Nodes = append(owners.Nodes, member{User: &memberUser{ID: "gid://gitlab/User/7"}})
	if !instance.ownedBy(owners) {
		t.Error("user 7 does not own a namespace it is a direct owner of")
	}
}

// TestClaimOwnershipSkipsOwnedNamespaces checks that the ownership of a group or
// project the user already directly owns is not written again, and that it is
// for the others.
func TestClaimOwnershipSkipsOwnedNamespaces(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleDestination)

	var writes atomic.Int64

	mux.HandleFunc("/api/v4/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/members/") {
			writes.Add(1)
			writeJSONResponse(w, http.StatusOK, `{"id": 1, "access_level": 50}`)

			return
		}

		w.WriteHeader(http.StatusNotFound)
	})

	instance.discovery.owned.add(ownedProject, "copy/owned")
	instance.discovery.owned.add(ownedGroup, "copy")

	if err := instance.ClaimOwnershipToProject(&gitlab.Project{ID: 1, PathWithNamespace: "copy/owned"}); err != nil {
		t.Fatalf("claim of an owned project: %v", err)
	}

	if err := instance.ClaimOwnershipToGroup(&gitlab.Group{ID: 2, FullPath: "copy"}); err != nil {
		t.Fatalf("claim of an owned group: %v", err)
	}

	if got := writes.Load(); got != 0 {
		t.Errorf("membership writes for owned namespaces = %d, want 0", got)
	}

	if err := instance.ClaimOwnershipToProject(&gitlab.Project{ID: 3, PathWithNamespace: "copy/other"}); err != nil {
		t.Fatalf("claim of another project: %v", err)
	}

	if got := writes.Load(); got != 1 {
		t.Errorf("membership writes for a project not owned yet = %d, want 1", got)
	}
}

func TestPrefetchGroupOwnership(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleDestination)

	mux.HandleFunc("/api/graphql", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			writeJSONResponse(w, http.StatusOK, `{"data": {"groups": {"nodes": [
				{"fullPath": "copy", "members": {"pageInfo": {"hasNextPage": false}, "nodes": [{"user": {"id": "gid://gitlab/User/1"}}]}},
				{"fullPath": "copy/sub", "members": {"pageInfo": {"hasNextPage": false}, "nodes": [{"user": {"id": "gid://gitlab/User/2"}}]}}]}}}`)
		}
	})

	instance.AddGroup(&gitlab.Group{ID: 10, FullPath: "copy"})
	instance.AddGroup(&gitlab.Group{ID: 11, FullPath: "copy/sub"})

	mapping := &mirrorcfg.MirrorMapping{Groups: map[string]*mirrorcfg.MirroringOptions{
		"team":     {DestinationPath: "copy", ClaimOwnership: new(true)},
		"team/sub": {DestinationPath: "copy/sub", ClaimOwnership: new(true)},
	}}

	instance.prefetchGroupOwnership(mapping)

	if !instance.discovery.owned.has(ownedGroup, "copy") {
		t.Error("the group the user owns is not known as owned")
	}

	if instance.discovery.owned.has(ownedGroup, "copy/sub") {
		t.Error("a group another user owns is known as owned")
	}
}
