package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// newTestClient returns a retryable client instrumented like the GitLab ones,
// and the reader holding what it recorded.
const httpClientDuration = "http.client.request.duration"

func newTestClient(t *testing.T, role string) (*retryablehttp.Client, *sdkmetric.ManualReader) {
	t.Helper()

	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) }) //nolint:errcheck // test cleanup

	api := NewAPIInstrumentation(provider, role)

	client := retryablehttp.NewClient()
	client.Logger = nil
	client.RetryMax = 2
	client.RetryWaitMin = time.Millisecond
	client.RetryWaitMax = time.Millisecond
	client.HTTPClient.Transport = api.Interceptor(http.DefaultTransport)
	client.RequestLogHook = api.RetryHook

	return client, reader
}

func collect(t *testing.T, reader *sdkmetric.ManualReader) map[string]metricdata.Metrics {
	t.Helper()

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}

	byName := make(map[string]metricdata.Metrics)

	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			byName[m.Name] = m
		}
	}

	return byName
}

// counterValue sums the data points of a counter matching every attribute in want.
func counterValue(t *testing.T, metrics map[string]metricdata.Metrics, name string, want ...attribute.KeyValue) int64 {
	t.Helper()

	m, ok := metrics[name]
	if !ok {
		return 0
	}

	sum, ok := m.Data.(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("%s is a %T, want an int64 sum", name, m.Data)
	}

	var total int64

	for _, point := range sum.DataPoints {
		if hasAttributes(point.Attributes, want) {
			total += point.Value
		}
	}

	return total
}

func hasAttributes(set attribute.Set, want []attribute.KeyValue) bool {
	for _, kv := range want {
		got, ok := set.Value(kv.Key)
		if !ok || got != kv.Value {
			return false
		}
	}

	return true
}

// histogramCount sums the observations of a float64 histogram whose data points
// match every attribute in want.
func histogramCount(t *testing.T, metrics map[string]metricdata.Metrics, name string, want ...attribute.KeyValue) uint64 {
	t.Helper()

	m, ok := metrics[name]
	if !ok {
		return 0
	}

	hist, ok := m.Data.(metricdata.Histogram[float64])
	if !ok {
		t.Fatalf("%s is a %T, want a float64 histogram", name, m.Data)
	}

	var count uint64

	for _, point := range hist.DataPoints {
		if hasAttributes(point.Attributes, want) {
			count += point.Count
		}
	}

	return count
}

func TestAPIInstrumentationRecordsAttemptsAndRetries(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r

		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)

			return
		}

		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	client, reader := newTestClient(t, "destination")

	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	_ = resp.Body.Close() //nolint:errcheck // test

	metrics := collect(t, reader)
	role := attribute.String(AttrRole, "destination")
	get := attribute.String("http.request.method", http.MethodGet)
	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}

	address := attribute.String("server.address", serverURL.Hostname())

	failed := histogramCount(t, metrics, httpClientDuration, role, get, address,
		attribute.Int("http.response.status_code", http.StatusServiceUnavailable), attribute.String("error.type", "503"))
	if failed != 1 {
		t.Errorf("503 requests = %d, want 1", failed)
	}

	succeeded := histogramCount(t, metrics, httpClientDuration, role, get, address, attribute.Int("http.response.status_code", http.StatusOK))
	if succeeded != 1 {
		t.Errorf("200 requests = %d, want 1", succeeded)
	}

	if got := counterValue(t, metrics, MetricAPIRetries, role); got != 1 {
		t.Errorf("retries = %d, want 1", got)
	}
}

func TestAPIInstrumentationSuccessHasNoErrorType(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r

		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	client, reader := newTestClient(t, "source")

	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	_ = resp.Body.Close() //nolint:errcheck // test

	hist, ok := collect(t, reader)[httpClientDuration].Data.(metricdata.Histogram[float64])
	if !ok || len(hist.DataPoints) != 1 {
		t.Fatalf("%s missing or not a single float64 histogram point", httpClientDuration)
	}

	if _, has := hist.DataPoints[0].Attributes.Value("error.type"); has {
		t.Error("a successful request carries error.type")
	}
}

func TestAPIInstrumentationRecordsTransportErrors(t *testing.T) {
	t.Parallel()

	endpoint := closedPortURL(t)

	client, reader := newTestClient(t, "source")
	client.RetryMax = 0

	resp, err := client.Get(endpoint)
	if err == nil {
		_ = resp.Body.Close() //nolint:errcheck // test

		t.Fatal("Get() succeeded against a closed port")
	}

	metrics := collect(t, reader)

	hist, ok := metrics[httpClientDuration].Data.(metricdata.Histogram[float64])
	if !ok || len(hist.DataPoints) != 1 {
		t.Fatalf("%s missing or not a single float64 histogram point", httpClientDuration)
	}

	attrs := hist.DataPoints[0].Attributes
	if errorType, _ := attrs.Value("error.type"); errorType.AsString() == "" {
		t.Error("a transport error carries no error.type")
	}

	if _, has := attrs.Value("http.response.status_code"); has {
		t.Error("a transport error carries an http.response.status_code")
	}

	if got := counterValue(t, metrics, MetricAPIRetries); got != 0 {
		t.Errorf("retries = %d, want 0", got)
	}
}

func TestAPIInstrumentationRecordSlotWait(t *testing.T) {
	t.Parallel()

	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) }) //nolint:errcheck // test cleanup

	api := NewAPIInstrumentation(provider, "destination")
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://gitlab.example.com/api/v4/projects", http.NoBody)

	api.RecordSlotWait(req, 2*time.Second)

	if got := histogramCount(t, collect(t, reader), MetricAPISlotWait, attribute.String(AttrRole, "destination")); got != 1 {
		t.Errorf("slot wait observations = %d, want 1", got)
	}
}
