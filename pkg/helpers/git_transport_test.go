package helpers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const hookDuration = 100 * time.Millisecond

func TestDrainPushTransportWaitsForTheServer(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		write := func(text string) {
			_, err := io.WriteString(writer, text)
			if err != nil {
				t.Errorf("answer %s: %v", request.URL.Path, err)
			}
		}

		write("status;")

		err := http.NewResponseController(writer).Flush()
		if err != nil {
			t.Errorf("flush: %v", err)
		}

		// The post-receive hooks run after the status report was sent.
		time.Sleep(hookDuration)
		write("hooks done")
	}))
	t.Cleanup(server.Close)

	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/app.git/git-receive-pack", http.NoBody)
	if err != nil {
		t.Fatalf("create the request: %v", err)
	}

	started := time.Now()

	response, err := (&drainPushTransport{base: http.DefaultTransport}).RoundTrip(request)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}

	t.Cleanup(func() {
		closeErr := response.Body.Close()
		if closeErr != nil {
			t.Errorf("close the answer: %v", closeErr)
		}
	})

	if elapsed := time.Since(started); elapsed < hookDuration {
		t.Errorf("RoundTrip returned after %s, before the server was done", elapsed)
	}

	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "status;hooks done" {
		t.Errorf("body = %q, error = %v", body, err)
	}
}
