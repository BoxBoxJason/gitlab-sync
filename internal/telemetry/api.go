package telemetry

import (
	"net/http"
	"strconv"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/semconv/v1.45.0/httpconv"
	"go.uber.org/zap"
)

const (
	// MetricAPIRetries counts the GitLab API requests that retried a failed attempt.
	MetricAPIRetries = "gitlab_sync.api.retries"
	// MetricAPISlotWait is the time an API request waited for a free --api-concurrency slot.
	MetricAPISlotWait = "gitlab_sync.api.slot.wait.duration"

	httpErrorStatus = 400
)

// apiDurationBuckets are the bucket boundaries, in seconds, of the API request
// duration histogram: the HTTP semantic conventions ones, extended for the
// slow calls a big GitLab instance can have.
//
//nolint:gochecknoglobals // read-only bucket boundaries
var apiDurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10, 30, 60}

// slotWaitBuckets are the bucket boundaries, in seconds, of the API slot wait:
// from no wait at all to a client starved by a too small --api-concurrency.
//
//nolint:gochecknoglobals // read-only bucket boundaries
var slotWaitBuckets = []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10, 30, 60, 300}

// APIInstrumentation measures the HTTP calls one GitLab client makes.
//
// The request duration follows the OpenTelemetry HTTP client semantic
// conventions (http.client.request.duration, whose count is the number of
// requests), with the gitlab_sync.role attribute added to tell the source and
// destination instances apart, even when they are the same server.
type APIInstrumentation struct {
	role     attribute.KeyValue
	duration httpconv.ClientRequestDuration
	retries  metric.Int64Counter
	slotWait metric.Float64Histogram
}

// NewAPIInstrumentation creates the API instruments for the GitLab instance
// playing role, from provider (otel.GetMeterProvider() in production).
// Instruments that cannot be created fall back to no-ops: telemetry never
// breaks the mirroring.
func NewAPIInstrumentation(provider metric.MeterProvider, role string) *APIInstrumentation {
	meter := provider.Meter(ScopeName)

	duration, err := httpconv.NewClientRequestDuration(meter, metric.WithExplicitBucketBoundaries(apiDurationBuckets...))
	logInstrumentError(duration.Name(), err)

	retries, err := meter.Int64Counter(MetricAPIRetries,
		metric.WithDescription("HTTP requests to the GitLab API that were retries of a failed attempt."),
		metric.WithUnit("{retry}"),
	)
	logInstrumentError(MetricAPIRetries, err)

	slotWait, err := meter.Float64Histogram(MetricAPISlotWait,
		metric.WithDescription("Time a GitLab API request waited for a free --api-concurrency slot before being sent."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(slotWaitBuckets...),
	)
	logInstrumentError(MetricAPISlotWait, err)

	return &APIInstrumentation{
		role:     attribute.String(AttrRole, role),
		duration: duration,
		retries:  retries,
		slotWait: slotWait,
	}
}

// Interceptor wraps next so every HTTP attempt is timed. Its signature matches
// gitlab.Interceptor.
//
// It measures the request as the server sees it: it must sit inside any
// concurrency limiter, the time spent waiting for a slot being recorded apart
// by RecordSlotWait.
func (a *APIInstrumentation) Interceptor(next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}

	return &instrumentedTransport{next: next, api: a}
}

// instrumentedTransport times every round trip it forwards to next.
type instrumentedTransport struct {
	next http.RoundTripper
	api  *APIInstrumentation
}

// RoundTrip implements http.RoundTripper.
func (t *instrumentedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.next.RoundTrip(req)
	t.record(req, resp, err, time.Since(start))

	if err != nil {
		return nil, err //nolint:wrapcheck // a transparent RoundTripper must not alter errors
	}

	return resp, nil
}

// CloseIdleConnections forwards to the wrapped transport, so
// http.Client.CloseIdleConnections still reaches it.
func (t *instrumentedTransport) CloseIdleConnections() {
	if closer, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

// record records one round trip of req, which got resp or err after elapsed.
func (t *instrumentedTransport) record(req *http.Request, resp *http.Response, err error, elapsed time.Duration) {
	duration := t.api.duration
	attrs := []attribute.KeyValue{t.api.role}

	if scheme := req.URL.Scheme; scheme != "" {
		attrs = append(attrs, duration.AttrURLScheme(scheme))
	}

	switch {
	case err != nil:
		attrs = append(attrs, semconv.ErrorType(err))
	case resp != nil:
		attrs = append(attrs, duration.AttrResponseStatusCode(resp.StatusCode))
		if resp.StatusCode >= httpErrorStatus {
			attrs = append(attrs, duration.AttrErrorType(httpconv.ErrorTypeAttr(strconv.Itoa(resp.StatusCode))))
		}
	default:
		// No error and no response: a broken transport, nothing more to describe.
	}

	duration.Record(req.Context(), elapsed.Seconds(), requestMethod(req.Method), req.URL.Hostname(), serverPort(req), attrs...)
}

// RetryHook counts the retries. retryablehttp calls it before every attempt,
// starting at attempt 0, so only the following attempts are retries. Its
// signature matches retryablehttp.RequestLogHook.
func (a *APIInstrumentation) RetryHook(logger retryablehttp.Logger, req *http.Request, attempt int) {
	_ = logger // part of the hook signature, unused

	if attempt > 0 {
		a.retries.Add(req.Context(), 1, metric.WithAttributes(a.role))
	}
}

// RecordSlotWait records how long req waited for a free API concurrency slot.
func (a *APIInstrumentation) RecordSlotWait(req *http.Request, wait time.Duration) {
	a.slotWait.Record(req.Context(), wait.Seconds(), metric.WithAttributes(a.role))
}

// requestMethod returns the http.request.method value of method: the method
// itself when the semantic conventions know it, "_OTHER" otherwise.
func requestMethod(method string) httpconv.RequestMethodAttr {
	switch method {
	case http.MethodConnect, http.MethodDelete, http.MethodGet, http.MethodHead,
		http.MethodOptions, http.MethodPatch, http.MethodPost, http.MethodPut, http.MethodTrace:
		return httpconv.RequestMethodAttr(method)
	default:
		return httpconv.RequestMethodOther
	}
}

// serverPort returns the port req is sent to, defaulting to the one of its scheme.
func serverPort(req *http.Request) int {
	port, err := strconv.Atoi(req.URL.Port())
	if err == nil {
		return port
	}

	if req.URL.Scheme == "http" {
		return 80 //nolint:mnd // default HTTP port
	}

	return 443 //nolint:mnd // default HTTPS port
}

func logInstrumentError(name string, err error) {
	if err != nil {
		zap.L().Debug("Failed to create a metric instrument", zap.String("instrument", name), zap.Error(err))
	}
}
