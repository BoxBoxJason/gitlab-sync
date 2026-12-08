//go:build e2e

package e2e

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"

	colmetricspb "go.opentelemetry.io/proto/slim/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/slim/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/slim/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

// metricsPath is where an OTLP/HTTP exporter sends the metrics, under the
// OTEL_EXPORTER_OTLP_ENDPOINT base URL.
const metricsPath = "/v1/metrics"

// series is the last value received for one metric and one set of attributes.
// The exporter sends cumulative values, so the last export of a run holds its
// totals. The value of a histogram is its count.
type series struct {
	attributes map[string]string
	metric     string
	value      float64
}

// collector is an OTLP/HTTP metrics receiver, for the scenarios about the
// metrics. It keeps what the last run of the binary exported.
type collector struct {
	server *httptest.Server
	// series holds the last value of every series, by metric and attributes.
	series map[string]*series
	// resources are the resource attributes of every export received.
	resources []map[string]string
	// errs are the exports that could not be decoded.
	errs    []error
	exports int
	mu      sync.Mutex
}

func newCollector() *collector {
	created := &collector{series: make(map[string]*series)}
	created.server = httptest.NewServer(http.HandlerFunc(created.handle))

	return created
}

func (c *collector) close() {
	c.server.Close()
}

// reset forgets what the previous runs exported.
func (c *collector) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.series = make(map[string]*series)
	c.resources = nil
	c.errs = nil
	c.exports = 0
}

func (c *collector) handle(writer http.ResponseWriter, request *http.Request) {
	export, err := decodeExport(request)
	if err != nil {
		c.mu.Lock()
		c.errs = append(c.errs, err)
		c.mu.Unlock()

		http.Error(writer, err.Error(), http.StatusBadRequest)

		return
	}

	c.record(export)

	response, err := proto.Marshal(&colmetricspb.ExportMetricsServiceResponse{})
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)

		return
	}

	writer.Header().Set("Content-Type", "application/x-protobuf")
	_, _ = writer.Write(response) //nolint:errcheck // the exporter retries a failed export
}

func decodeExport(request *http.Request) (*colmetricspb.ExportMetricsServiceRequest, error) {
	if request.Method != http.MethodPost || request.URL.Path != metricsPath {
		return nil, fmt.Errorf("unexpected %s %s, want POST %s", request.Method, request.URL.Path, metricsPath)
	}

	if contentType := request.Header.Get("Content-Type"); contentType != "application/x-protobuf" {
		return nil, fmt.Errorf("unexpected Content-Type %q, want application/x-protobuf", contentType)
	}

	var body io.Reader = request.Body

	if request.Header.Get("Content-Encoding") == "gzip" {
		unzipped, err := gzip.NewReader(request.Body)
		if err != nil {
			return nil, fmt.Errorf("open the gzip body: %w", err)
		}

		body = unzipped
	}

	payload, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("read the export: %w", err)
	}

	export := &colmetricspb.ExportMetricsServiceRequest{}

	err = proto.Unmarshal(payload, export)
	if err != nil {
		return nil, fmt.Errorf("decode the export: %w", err)
	}

	return export, nil
}

func (c *collector) record(export *colmetricspb.ExportMetricsServiceRequest) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.exports++

	for _, resourceMetrics := range export.GetResourceMetrics() {
		c.resources = append(c.resources, attributeMap(resourceMetrics.GetResource().GetAttributes()))

		for _, scopeMetrics := range resourceMetrics.GetScopeMetrics() {
			for _, metric := range scopeMetrics.GetMetrics() {
				for _, point := range dataPoints(metric) {
					key := metric.GetName() + "{" + formatAttributes(point.attributes) + "}"
					c.series[key] = point
				}
			}
		}
	}
}

// dataPoints flattens the data points of a metric, whatever its type.
func dataPoints(metric *metricspb.Metric) []*series {
	var points []*series

	add := func(attributes []*commonpb.KeyValue, value float64) {
		points = append(points, &series{metric: metric.GetName(), attributes: attributeMap(attributes), value: value})
	}

	for _, point := range metric.GetSum().GetDataPoints() {
		add(point.GetAttributes(), numberValue(point))
	}

	for _, point := range metric.GetGauge().GetDataPoints() {
		add(point.GetAttributes(), numberValue(point))
	}

	for _, point := range metric.GetHistogram().GetDataPoints() {
		add(point.GetAttributes(), float64(point.GetCount()))
	}

	return points
}

func numberValue(point *metricspb.NumberDataPoint) float64 {
	if value, ok := point.GetValue().(*metricspb.NumberDataPoint_AsInt); ok {
		return float64(value.AsInt)
	}

	return point.GetAsDouble()
}

func attributeMap(attributes []*commonpb.KeyValue) map[string]string {
	converted := make(map[string]string, len(attributes))

	for _, attribute := range attributes {
		converted[attribute.GetKey()] = anyValueString(attribute.GetValue())
	}

	return converted
}

func anyValueString(value *commonpb.AnyValue) string {
	switch typed := value.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return typed.StringValue
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(typed.IntValue, 10)
	case *commonpb.AnyValue_BoolValue:
		return strconv.FormatBool(typed.BoolValue)
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(typed.DoubleValue, 'g', -1, 64)
	default:
		return value.String()
	}
}

func formatAttributes(attributes map[string]string) string {
	pairs := make([]string, 0, len(attributes))

	for key, value := range attributes {
		pairs = append(pairs, key+"="+value)
	}

	slices.Sort(pairs)

	return strings.Join(pairs, ",")
}

// snapshot returns what the last run exported, or an error when an export
// could not be decoded.
func (c *collector) snapshot() (*received, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.errs) > 0 {
		return nil, fmt.Errorf("the collector rejected exports: %w", errors.Join(c.errs...))
	}

	snapshot := &received{exports: c.exports, resources: slices.Clone(c.resources)}
	for _, current := range c.series {
		snapshot.series = append(snapshot.series, current)
	}

	slices.SortFunc(snapshot.series, func(a, b *series) int {
		return strings.Compare(a.metric+formatAttributes(a.attributes), b.metric+formatAttributes(b.attributes))
	})

	return snapshot, nil
}

// received is what the collector received from one run.
type received struct {
	series    []*series
	resources []map[string]string
	exports   int
}

// String lists every series received, to explain a failed assertion.
func (r *received) String() string {
	if len(r.series) == 0 {
		return fmt.Sprintf("\nreceived %d exports, without any series", r.exports)
	}

	var text strings.Builder

	fmt.Fprintf(&text, "\nreceived %d exports with the series:", r.exports)

	for _, current := range r.series {
		fmt.Fprintf(&text, "\n  %s{%s} = %g", current.metric, formatAttributes(current.attributes), current.value)
	}

	return text.String()
}

// of returns the series of a metric.
func (r *received) of(metric string) []*series {
	var matching []*series

	for _, current := range r.series {
		if current.metric == metric {
			matching = append(matching, current)
		}
	}

	return matching
}
