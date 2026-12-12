//go:build bench

package bench

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// dechunk reads a chunked request body before handing the request to next:
// the CGI handler refuses chunked bodies, which git sends for a pack over
// http.postBuffer. GitLab accepts them, so the client is left alone.
func dechunk(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.ContentLength < 0 {
			body, err := io.ReadAll(request.Body)
			if err != nil {
				http.Error(writer, err.Error(), http.StatusBadRequest)

				return
			}

			request.Body = io.NopCloser(bytes.NewReader(body))
			request.ContentLength = int64(len(body))
			request.TransferEncoding = nil
		}

		next.ServeHTTP(writer, request)
	})
}

// httpBackend locates git http-backend, which serves the repositories.
func httpBackend(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "--exec-path").Output()
	if err != nil {
		return "", fmt.Errorf("%w: git is required for the benchmarks: %w", errMissingTool, err)
	}

	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")

	_, err = os.Stat(backend)
	if err != nil {
		return "", fmt.Errorf("%w: git http-backend is required for the benchmarks: %w", errMissingTool, err)
	}

	return backend, nil
}
