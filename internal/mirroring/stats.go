package mirroring

import (
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/boxboxjason/gitlab-sync/pkg/helpers"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
)

// requestCounter counts the HTTP requests an instance sends to the GitLab API,
// retries included, so the run can report what it cost (see logRunSummary).
//
// It wraps the transport of the API client, under the concurrency limiter:
// every attempt the retrying client makes goes through it once. That client
// also downloads release assets from web routes and follows their redirects,
// possibly to object storage on another host: only requests to an /api/ path
// of the instance itself are counted.
type requestCounter struct {
	next    http.RoundTripper
	host    string
	rest    atomic.Int64
	graphQL atomic.Int64
}

// countRequests makes g count the requests its API client sends.
func (g *GitlabInstance) countRequests() {
	httpClient := g.Gitlab.HTTPClient()

	next := httpClient.Transport
	if next == nil {
		next = http.DefaultTransport
	}

	g.requests = &requestCounter{next: next, host: g.Gitlab.BaseURL().Host}
	httpClient.Transport = g.requests
}

// RoundTrip implements http.RoundTripper.
func (c *requestCounter) RoundTrip(req *http.Request) (*http.Response, error) {
	switch {
	case req.URL.Host != c.host || !strings.Contains(req.URL.Path, "/api/"):
		// Not an API request: a release asset download or a redirect hop.
	case strings.HasSuffix(req.URL.Path, gitlab.GraphQLAPIEndpoint):
		c.graphQL.Add(1)
	default:
		c.rest.Add(1)
	}

	return c.next.RoundTrip(req) //nolint:wrapcheck // transparent wrapper, the error is the transport's own
}

// CloseIdleConnections forwards to the wrapped transport, so http.Client.CloseIdleConnections
// (called by the retrying client after failures) still reaches it.
func (c *requestCounter) CloseIdleConnections() {
	if closer, ok := c.next.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

// requestCount is how many API requests an instance sent.
type requestCount struct {
	rest    int64
	graphQL int64
}

// requestCounts returns how many REST and GraphQL requests g sent so far. An
// instance built without a counter reports zero.
func (g *GitlabInstance) requestCounts() requestCount {
	if g == nil || g.requests == nil {
		return requestCount{}
	}

	return requestCount{rest: g.requests.rest.Load(), graphQL: g.requests.graphQL.Load()}
}

// logRunSummary logs what the run cost: its duration, the API requests sent to
// each instance and the git transfers made. It is the figure to compare two
// runs, or two versions, against.
func logRunSummary(started time.Time, source, destination *GitlabInstance) {
	sourceRequests := source.requestCounts()
	destinationRequests := destination.requestCounts()
	git := helpers.GitStatsSnapshot()

	zap.L().Info("Run summary",
		zap.Duration("duration", time.Since(started).Round(time.Millisecond)),
		zap.Int64("sourceAPIRequests", sourceRequests.rest),
		zap.Int64("sourceGraphQLRequests", sourceRequests.graphQL),
		zap.Int64("destinationAPIRequests", destinationRequests.rest),
		zap.Int64("destinationGraphQLRequests", destinationRequests.graphQL),
		zap.Int64("gitClones", git.Clones),
		zap.Int64("gitFetches", git.Fetches),
		zap.Int64("gitPushes", git.Pushes),
		zap.Int64("gitUpToDate", git.UpToDate),
		zap.Int64("gitBytesReceived", git.BytesReceived),
		zap.Int64("gitBytesSent", git.BytesSent),
	)
}
