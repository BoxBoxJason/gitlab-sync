package mirroring

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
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

// TestPrefetchProjectOwners checks that the owners of the destination projects
// are read along with their entity keys, and that an instance that cannot
// answer the owners still gives the entity keys.
func TestPrefetchProjectOwners(t *testing.T) {
	t.Parallel()

	for _, ownersAnswered := range []bool{true, false} {
		mux, instance := setupEmptyTestServer(t, RoleDestination)

		mux.HandleFunc("/api/graphql", func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)

				return
			}

			members := ""
			if strings.Contains(string(body), "projectMembers") {
				if !ownersAnswered {
					writeJSONResponse(w, http.StatusOK, `{"errors": [{"message": "unknown argument accessLevels"}]}`)

					return
				}

				members = `, "members": {"pageInfo": {"hasNextPage": false}, "nodes": [{"user": {"id": "gid://gitlab/User/1"}}]}`
			}

			writeJSONResponse(w, http.StatusOK, `{"data": {"projects": {"nodes": [{"fullPath": "copy/app",
				"issues": {"pageInfo": {"hasNextPage": false}, "nodes": [{"title": "a"}]},
				"releases": {"pageInfo": {"hasNextPage": false}, "nodes": []}`+members+`}]}}}`)
		})

		instance.prefetchProjectDetails([]string{"copy/app"}, projectDetailsQuery)

		if got := instance.discovery.owned.has(ownedProject, "copy/app"); got != ownersAnswered {
			t.Errorf("owners answered %t: project known as owned = %t", ownersAnswered, got)
		}

		if _, ok := instance.discovery.entityKeys.get(telemetry.EntityIssue, "copy/app"); !ok {
			t.Errorf("owners answered %t: the issue keys were not prefetched", ownersAnswered)
		}
	}
}

// TestPrefetchProjectOwnersOnly checks that the projects whose owners alone are
// of use are read without their issues and releases, and are not known as
// holding none.
func TestPrefetchProjectOwnersOnly(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleDestination)

	mux.HandleFunc("/api/graphql", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), "issues") {
			w.WriteHeader(http.StatusBadRequest)

			return
		}

		writeJSONResponse(w, http.StatusOK, `{"data": {"projects": {"nodes": [{"fullPath": "copy/app",
			"members": {"pageInfo": {"hasNextPage": false}, "nodes": [{"user": {"id": "gid://gitlab/User/1"}}]}}]}}}`)
	})

	instance.prefetchProjectDetails([]string{"copy/app"}, ownersQuery)

	if !instance.discovery.owned.has(ownedProject, "copy/app") {
		t.Error("the project is not known as owned")
	}

	if _, ok := instance.discovery.entityKeys.get(telemetry.EntityIssue, "copy/app"); ok {
		t.Error("the issue keys of a project read for its owners alone are known")
	}
}
