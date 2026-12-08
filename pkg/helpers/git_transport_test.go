package helpers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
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

const testIdleTimeout = 100 * time.Millisecond

// TestIdleTimeoutTransportDropsStalledTransfers checks that a server that stops
// sending mid-answer fails the read instead of hanging it forever.
func TestIdleTimeoutTransportDropsStalledTransfers(t *testing.T) {
	t.Parallel()

	stall := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, "partial") //nolint:errcheck // the client side is what is tested

		_ = http.NewResponseController(writer).Flush() //nolint:errcheck // same

		select {
		case <-stall:
		case <-request.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	// Registered after server.Close so it runs first: Close waits for the handler.
	t.Cleanup(func() { close(stall) })

	client := &http.Client{Transport: newIdleTimeoutTransport(testIdleTimeout)}

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, http.NoBody)
	if err != nil {
		t.Fatalf("create the request: %v", err)
	}

	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}

	t.Cleanup(func() { _ = response.Body.Close() }) //nolint:errcheck // the read error is the one checked

	readDone := make(chan error, 1)

	go func() {
		_, readErr := io.ReadAll(response.Body)
		readDone <- readErr
	}()

	select {
	case readErr := <-readDone:
		if readErr == nil {
			t.Fatal("reading a stalled answer succeeded, want a timeout")
		}
	case <-time.After(20 * testIdleTimeout):
		t.Fatal("reading a stalled answer still hangs, long after the idle timeout")
	}
}

// TestIdleTimeoutTransportKeepsActiveUploads checks that an upload outlasting
// the idle timeout is not cut while it keeps sending data, although the
// transport waits on a read for the whole upload.
func TestIdleTimeoutTransportKeepsActiveUploads(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read the upload: %v", err)
		}

		_, _ = io.WriteString(writer, strconv.Itoa(len(body))) //nolint:errcheck // the client side checks the answer
	}))
	t.Cleanup(server.Close)

	const chunks = 10

	bodyReader, bodyWriter := io.Pipe()

	go func() {
		for range chunks {
			time.Sleep(testIdleTimeout / 3)

			if _, err := bodyWriter.Write([]byte("x")); err != nil {
				return
			}
		}

		_ = bodyWriter.Close() //nolint:errcheck // a pipe writer close never fails
	}()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL, bodyReader)
	if err != nil {
		t.Fatalf("create the request: %v", err)
	}

	response, err := (&http.Client{Transport: newIdleTimeoutTransport(testIdleTimeout)}).Do(request)
	if err != nil {
		t.Fatalf("an active upload lasting %s failed: %v", chunks*testIdleTimeout/3, err)
	}

	t.Cleanup(func() { _ = response.Body.Close() }) //nolint:errcheck // nothing left to check

	answer, err := io.ReadAll(response.Body)
	if err != nil || string(answer) != strconv.Itoa(chunks) {
		t.Fatalf("answer = %q, %v; want %q", answer, err, strconv.Itoa(chunks))
	}
}
