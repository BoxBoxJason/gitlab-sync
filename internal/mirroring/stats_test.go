package mirroring

import (
	"net/http"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

func TestRequestCounterCountsRESTAndGraphQLApart(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleDestination)

	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w)

			return
		}

		writeJSONResponse(w, http.StatusOK, `{"version":"19.6.0"}`)
	})
	mux.HandleFunc("/api/graphql", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w)

			return
		}

		writeJSONResponse(w, http.StatusOK, `{"data":{}}`)
	})

	// NewGitlabInstance already asked for the current user.
	counts := instance.requestCounts()
	if counts.rest != 1 || counts.graphQL != 0 {
		t.Fatalf("after creation: got %+v, want 1 REST and 0 GraphQL requests", counts)
	}

	_, _, err := instance.Gitlab.Version.GetVersion()
	if err != nil {
		t.Fatalf("GetVersion: %v", err)
	}

	for range 2 {
		_, err = instance.Gitlab.GraphQL.Do(gitlab.GraphQLQuery{Query: "{ currentUser { id } }"}, &struct{}{})
		if err != nil {
			t.Fatalf("GraphQL: %v", err)
		}
	}

	counts = instance.requestCounts()
	if counts.rest != 2 || counts.graphQL != 2 {
		t.Fatalf("got %+v, want 2 REST and 2 GraphQL requests", counts)
	}
}

func TestRequestCounterCountsEveryRetry(t *testing.T) {
	t.Parallel()

	mux, instance := setupEmptyTestServer(t, RoleSource)

	// The retrying client is configured without retries by the helper: build one with retries.
	client, err := gitlab.NewClient("token",
		gitlab.WithBaseURL(instance.Gitlab.BaseURL().String()),
		gitlab.WithCustomRetryMax(2),
		gitlab.WithCustomRetryWaitMinMax(time.Millisecond, time.Millisecond),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	retried := &GitlabInstance{Gitlab: client}
	retried.countRequests()

	attempts := 0

	mux.HandleFunc("/api/v4/version", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w)

			return
		}

		attempts++
		if attempts < 3 {
			w.WriteHeader(http.StatusBadGateway)

			return
		}

		writeJSONResponse(w, http.StatusOK, `{"version":"19.6.0"}`)
	})

	_, _, err = retried.Gitlab.Version.GetVersion()
	if err != nil {
		t.Fatalf("GetVersion: %v", err)
	}

	if counts := retried.requestCounts(); counts.rest != 3 {
		t.Fatalf("got %d REST requests for 3 attempts, want 3", counts.rest)
	}
}

func TestRequestCountsOfAnInstanceWithoutCounter(t *testing.T) {
	t.Parallel()

	var missing *GitlabInstance

	if counts := missing.requestCounts(); counts != (requestCount{}) {
		t.Fatalf("nil instance: got %+v, want none", counts)
	}

	if counts := (&GitlabInstance{}).requestCounts(); counts != (requestCount{}) {
		t.Fatalf("instance without counter: got %+v, want none", counts)
	}
}
