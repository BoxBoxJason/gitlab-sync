package telemetry

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel/metric/noop"
)

func TestInterceptorForwardsCloseIdleConnections(t *testing.T) {
	t.Parallel()

	next := &closeTrackingTransport{}

	transport, ok := NewAPIInstrumentation(noop.NewMeterProvider(), "source").Interceptor(next).(interface{ CloseIdleConnections() })
	if !ok {
		t.Fatal("the instrumented transport has no CloseIdleConnections")
	}

	transport.CloseIdleConnections()

	if !next.closed {
		t.Error("CloseIdleConnections was not forwarded to the wrapped transport")
	}
}

type closeTrackingTransport struct {
	http.RoundTripper

	closed bool
}

func (c *closeTrackingTransport) CloseIdleConnections() { c.closed = true }

func TestRequestMethod(t *testing.T) {
	t.Parallel()

	if got := requestMethod(http.MethodPatch); got != "PATCH" {
		t.Errorf("requestMethod(PATCH) = %q", got)
	}

	if got := requestMethod("PURGE"); got != "_OTHER" {
		t.Errorf("requestMethod(PURGE) = %q, want _OTHER", got)
	}
}

func TestServerPort(t *testing.T) {
	t.Parallel()

	tests := map[string]int{
		"https://gitlab.com/api":      443,
		"http://gitlab.local/api":     80,
		"http://127.0.0.1:8181/api":   8181,
		"https://gitlab.com:8443/api": 8443,
	}

	for raw, want := range tests {
		if got := serverPort(httptest.NewRequestWithContext(t.Context(), http.MethodGet, raw, http.NoBody)); got != want {
			t.Errorf("serverPort(%s) = %d, want %d", raw, got, want)
		}
	}
}
