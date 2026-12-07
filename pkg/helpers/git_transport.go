package helpers

import (
	"bytes"
	"fmt"
	"io"
	nethttp "net/http"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"go.uber.org/zap"
)

// go-git stops reading the answer of a push at the status report, which the
// server sends before running its post-receive hooks. Exiting then drops the
// connection and GitLab kills the hooks: no pipeline, no push event.
//
//nolint:gochecknoinits // the protocols must be installed before any concurrent git operation
func init() {
	gitClient := http.NewClient(&nethttp.Client{Transport: &drainPushTransport{base: nethttp.DefaultTransport}})

	client.InstallProtocol("http", gitClient)
	client.InstallProtocol("https", gitClient)
}

// drainPushTransport only hands the answer of a push back once the server is
// done with it.
type drainPushTransport struct {
	base nethttp.RoundTripper
}

// RoundTrip implements http.RoundTripper.
func (t *drainPushTransport) RoundTrip(request *nethttp.Request) (*nethttp.Response, error) {
	response, err := t.base.RoundTrip(request)
	if err != nil {
		return nil, fmt.Errorf("git request failed: %w", err)
	}

	if request.Method != nethttp.MethodPost || !strings.HasSuffix(request.URL.Path, "/git-receive-pack") {
		return response, nil
	}

	// A truncated answer is left for go-git to judge from the status report.
	body, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()

	if readErr != nil || closeErr != nil {
		zap.L().Warn("Failed to read the whole answer of a git push", zap.NamedError("read", readErr), zap.NamedError("close", closeErr))
	}

	response.Body = io.NopCloser(bytes.NewReader(body))

	return response, nil
}
