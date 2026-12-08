package telemetry

import (
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// installGlobalReader makes the global MeterProvider record into a ManualReader.
func installGlobalReader(t *testing.T) *sdkmetric.ManualReader {
	t.Helper()
	resetGlobalProvider(t)

	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))

	return reader
}

func TestRecordEntity(t *testing.T) { //nolint:paralleltest // swaps the global MeterProvider
	reader := installGlobalReader(t)

	RecordEntity(EntityProject, OperationCreate, OutcomeSuccess)
	RecordEntity(EntityProject, OperationCreate, OutcomeSuccess)
	RecordEntity(EntityProject, OperationSync, OutcomeFailure)
	RecordEntity(EntityGroup, OperationSkip, OutcomeSuccess)

	metrics := collect(t, reader)
	project := attribute.String(AttrEntity, EntityProject)

	tests := []struct {
		name string
		with []attribute.KeyValue
		want int64
	}{
		{"created projects", []attribute.KeyValue{project, attribute.String(AttrOperation, OperationCreate), attribute.String(AttrOutcome, OutcomeSuccess)}, 2},
		{"failed project syncs", []attribute.KeyValue{project, attribute.String(AttrOperation, OperationSync), attribute.String(AttrOutcome, OutcomeFailure)}, 1},
		{"all projects", []attribute.KeyValue{project}, 3},
		{"skipped groups", []attribute.KeyValue{attribute.String(AttrEntity, EntityGroup), attribute.String(AttrOperation, OperationSkip)}, 1},
	}

	for _, tt := range tests {
		if got := counterValue(t, metrics, MetricEntities, tt.with...); got != tt.want {
			t.Errorf("%s = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestRecordError(t *testing.T) { //nolint:paralleltest // swaps the global MeterProvider
	reader := installGlobalReader(t)

	RecordError(SeverityBlocking)
	RecordError(SeverityNonBlocking)
	RecordError(SeverityNonBlocking)

	metrics := collect(t, reader)

	if got := counterValue(t, metrics, MetricErrors, attribute.String(AttrSeverity, SeverityBlocking)); got != 1 {
		t.Errorf("blocking errors = %d, want 1", got)
	}

	if got := counterValue(t, metrics, MetricErrors, attribute.String(AttrSeverity, SeverityNonBlocking)); got != 2 {
		t.Errorf("non-blocking errors = %d, want 2", got)
	}
}

func TestRecordGitCache(t *testing.T) { //nolint:paralleltest // swaps the global MeterProvider
	reader := installGlobalReader(t)

	RecordGitCache("hit")
	RecordGitCache("hit")
	RecordGitCache("miss")

	metrics := collect(t, reader)

	if got := counterValue(t, metrics, MetricGitCache, attribute.String(AttrCacheResult, "hit")); got != 2 {
		t.Errorf("cache hits = %d, want 2", got)
	}

	if got := counterValue(t, metrics, MetricGitCache, attribute.String(AttrCacheResult, "miss")); got != 1 {
		t.Errorf("cache misses = %d, want 1", got)
	}
}

func TestRecordGitPush(t *testing.T) { //nolint:paralleltest // swaps the global MeterProvider
	reader := installGlobalReader(t)

	RecordGitPush(3*time.Second, nil)
	RecordGitPush(time.Second, errors.New("push rejected"))

	hist, ok := collect(t, reader)[MetricGitPushDuration].Data.(metricdata.Histogram[float64])
	if !ok {
		t.Fatal("gitlab_sync.git.push.duration missing or not a float64 histogram")
	}

	byOutcome := map[string]float64{}

	for _, point := range hist.DataPoints {
		outcome, _ := point.Attributes.Value(AttrOutcome)
		byOutcome[outcome.AsString()] += point.Sum
	}

	if byOutcome[OutcomeSuccess] != 3 || byOutcome[OutcomeFailure] != 1 {
		t.Errorf("push durations by outcome = %v, want success 3s and failure 1s", byOutcome)
	}
}

func TestTimePhase(t *testing.T) { //nolint:paralleltest // swaps the global MeterProvider
	reader := installGlobalReader(t)

	record := TimePhase(PhaseGroups)
	time.Sleep(10 * time.Millisecond)
	record()

	gauge, ok := collect(t, reader)[MetricPhaseDuration].Data.(metricdata.Gauge[float64])
	if !ok || len(gauge.DataPoints) != 1 {
		t.Fatal("gitlab_sync.phase.duration missing or not a single float64 gauge point")
	}

	point := gauge.DataPoints[0]
	if phase, _ := point.Attributes.Value(AttrPhase); phase.AsString() != PhaseGroups {
		t.Errorf("phase = %q, want %q", phase.AsString(), PhaseGroups)
	}

	if point.Value < 0.01 {
		t.Errorf("phase duration = %v, want at least 0.01s", point.Value)
	}
}
