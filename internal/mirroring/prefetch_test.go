package mirroring

import (
	"net/http"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
)

func TestEntitiesInSync(t *testing.T) {
	t.Parallel()

	source, destination := &GitlabInstance{}, &GitlabInstance{}
	sourceProject := &gitlab.Project{PathWithNamespace: "team/app"}
	destinationProject := &gitlab.Project{PathWithNamespace: "copy/app"}

	if entitiesInSync(telemetry.EntityIssue, source, destination, sourceProject, destinationProject) {
		t.Error("in sync without prefetched keys")
	}

	source.discovery.entityKeys.set(map[string][]string{"team/app": {"a", "b", "b"}}, map[string][]string{"team/app": {"v1"}})
	destination.discovery.entityKeys.set(map[string][]string{"copy/app": {"b", "a", "c"}}, map[string][]string{})

	if !entitiesInSync(telemetry.EntityIssue, source, destination, sourceProject, destinationProject) {
		t.Error("issues held by the destination are not in sync")
	}

	source.discovery.entityKeys.setStates(map[issueState][]string{{"team/app", true}: {"a"}})
	destination.discovery.entityKeys.setStates(map[issueState][]string{{"copy/app", false}: {"a"}})

	if entitiesInSync(telemetry.EntityIssue, source, destination, sourceProject, destinationProject) {
		t.Error("a closed issue whose copy is open is in sync")
	}

	if entitiesInSync(telemetry.EntityRelease, source, destination, sourceProject, destinationProject) {
		t.Error("releases whose destination keys are unknown are in sync")
	}

	destination.discovery.entityKeys.set(map[string][]string{}, map[string][]string{"copy/app": {}})

	if entitiesInSync(telemetry.EntityRelease, source, destination, sourceProject, destinationProject) {
		t.Error("a release missing from the destination is in sync")
	}
}

func TestPrefetchEntityKeys(t *testing.T) {
	t.Parallel()

	sourceMux, source := setupEmptyTestServer(t, RoleSource)
	destinationMux, destination := setupEmptyTestServer(t, RoleDestination)

	answer := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				writeJSONResponse(w, http.StatusOK, body)
			}
		}
	}

	sourceMux.HandleFunc("/api/graphql", answer(`{"data": {"projects": {"nodes": [
		{"fullPath": "team/app", "issues": {"pageInfo": {"hasNextPage": false}, "nodes": [{"title": "a"}]}, "releases": {"pageInfo": {"hasNextPage": true}, "nodes": [{"tagName": "v1"}]}}]}}}`))
	destinationMux.HandleFunc("/api/graphql", answer(`{"data": {"projects": {"nodes": [
		{"fullPath": "copy/app", "issues": {"pageInfo": {"hasNextPage": false}, "nodes": [{"title": "a"}]}, "releases": {"pageInfo": {"hasNextPage": false}, "nodes": [{"tagName": "v1"}]}}]}}}`))

	source.AddProject(&gitlab.Project{PathWithNamespace: "team/app"})
	destination.AddProject(&gitlab.Project{PathWithNamespace: "copy/app"})

	mapping := &mirrorcfg.MirrorMapping{Projects: map[string]*mirrorcfg.MirroringOptions{
		"team/app": {DestinationPath: "copy/app", MirrorIssues: new(true), MirrorReleases: new(true)},
	}}

	prefetchProjects(source, destination, mapping)

	if keys, ok := source.discovery.entityKeys.get(telemetry.EntityIssue, "team/app"); !ok || len(keys) != 1 {
		t.Errorf("source issue keys = %v, %t; want [a]", keys, ok)
	}

	// More than a page of releases: their keys are unknown.
	if _, ok := source.discovery.entityKeys.get(telemetry.EntityRelease, "team/app"); ok {
		t.Error("the source releases are known although they span more than a page")
	}

	if _, ok := destination.discovery.entityKeys.get(telemetry.EntityRelease, "copy/app"); !ok {
		t.Error("the destination releases were not prefetched")
	}
}
