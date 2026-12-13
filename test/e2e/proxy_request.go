//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
)

// isWrite tells whether the request changes something on the instance. A git
// fetch and a GraphQL query are POSTs that only read; a GraphQL mutation writes.
func (r *request) isWrite() bool {
	switch r.method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}

	if strings.HasSuffix(r.path, "/api/graphql") {
		return r.isGraphQLMutation()
	}

	return !strings.HasSuffix(r.path, "/git-upload-pack")
}

// isGraphQLMutation tells whether the request is a GraphQL mutation. A body that
// does not decode counts as one.
func (r *request) isGraphQLMutation() bool {
	var operation struct {
		Query string `json:"query"`
	}

	if json.Unmarshal(r.body, &operation) != nil {
		return true
	}

	return strings.HasPrefix(strings.TrimSpace(operation.Query), "mutation")
}
