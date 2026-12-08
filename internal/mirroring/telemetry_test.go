package mirroring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// installMeterReader makes the global MeterProvider record into a ManualReader
// for the test. Tests using it must not run in parallel.
func installMeterReader(t *testing.T) *sdkmetric.ManualReader {
	t.Helper()

	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(noop.NewMeterProvider()) })

	return reader
}

func collectMetrics(t *testing.T, reader *sdkmetric.ManualReader) map[string]metricdata.Metrics {
	t.Helper()

	var rm metricdata.ResourceMetrics

	err := reader.Collect(context.Background(), &rm)
	if err != nil {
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

// histogramMax returns the largest value recorded by the float64 histogram name.
func histogramMax(t *testing.T, metrics map[string]metricdata.Metrics, name string) float64 {
	t.Helper()

	hist, ok := metrics[name].Data.(metricdata.Histogram[float64])
	if !ok {
		t.Fatalf("%s missing or not a float64 histogram", name)
	}

	var highest float64

	for _, point := range hist.DataPoints {
		if value, defined := point.Max.Value(); defined && value > highest {
			highest = value
		}
	}

	return highest
}

// The API request duration must not include the wait for an --api-concurrency
// slot, which has its own metric: the limiter has to sit outside the interceptor.
func TestAPIDurationExcludesSlotWait(t *testing.T) { //nolint:paralleltest // swaps the global MeterProvider
	reader := installMeterReader(t)

	const serverDelay = 300 * time.Millisecond

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_ = request

		time.Sleep(serverDelay)
		writer.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	instance, err := NewGitlabInstance(&GitlabInstanceOpts{
		GitlabURL:      server.URL,
		Role:           RoleDestination,
		MaxRetries:     1,
		APIConcurrency: 1,
	})
	if err != nil {
		t.Fatalf("NewGitlabInstance() error = %v", err)
	}

	client := instance.Gitlab.HTTPClient()

	var waitGroup sync.WaitGroup

	for range 2 {
		waitGroup.Go(func() {
			resp, getErr := client.Get(server.URL) //nolint:noctx // test
			if getErr != nil {
				t.Error(getErr)

				return
			}

			_ = resp.Body.Close() //nolint:errcheck // test
		})
	}

	waitGroup.Wait()

	metrics := collectMetrics(t, reader)

	// One request waited for the other one's slot (about serverDelay), but each
	// one only spent about serverDelay on the server.
	if got := histogramMax(t, metrics, "http.client.request.duration"); got >= 1.7*serverDelay.Seconds() {
		t.Errorf("longest request duration = %.3fs, want about %.1fs: it includes the slot wait", got, serverDelay.Seconds())
	}

	if got := histogramMax(t, metrics, telemetry.MetricAPISlotWait); got < 0.8*serverDelay.Seconds() {
		t.Errorf("longest slot wait = %.3fs, want about %.1fs", got, serverDelay.Seconds())
	}
}

func TestMirrorProjectEntitiesRecordsEntities(t *testing.T) { //nolint:paralleltest // swaps the global MeterProvider and reads the process-wide error tally
	reader := installMeterReader(t)
	t.Cleanup(helpers.ResetReported)

	project := &gitlab.Project{HTTPURLToRepo: "https://gitlab.example.com/group/project.git"}

	mirrorProjectEntities(
		telemetry.EntityIssue,
		project,
		project,
		func(*gitlab.Project) (map[string]struct{}, error) {
			return map[string]struct{}{"existing": {}}, nil
		},
		func(*gitlab.Project) ([]string, error) {
			return []string{"existing", "new", "broken"}, nil
		},
		func(key string) string { return key },
		func(destination *gitlab.Project, key string) error {
			_ = destination

			if key == "broken" {
				return errors.New("boom")
			}

			return nil
		},
		createSequentially,
	)

	sum, ok := collectMetrics(t, reader)[telemetry.MetricEntities].Data.(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("%s missing or not an int64 sum", telemetry.MetricEntities)
	}

	got := map[string]int64{}

	for _, point := range sum.DataPoints {
		if entity, _ := point.Attributes.Value(telemetry.AttrEntity); entity != attribute.StringValue(telemetry.EntityIssue) {
			t.Errorf("entity = %q, want %q", entity.AsString(), telemetry.EntityIssue)
		}

		operation, _ := point.Attributes.Value(telemetry.AttrOperation)
		outcome, _ := point.Attributes.Value(telemetry.AttrOutcome)
		got[operation.AsString()+"/"+outcome.AsString()] += point.Value
	}

	want := map[string]int64{"skip/success": 1, "create/success": 1, "create/failure": 1}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("issues %s = %d, want %d (all: %v)", key, got[key], value, got)
		}
	}
}

func TestTaskFailures(t *testing.T) { //nolint:paralleltest // reads the process-wide error tally
	helpers.ResetReported()
	t.Cleanup(helpers.ResetReported)

	var failures taskFailures

	failures.Report(nil)

	if failures.Failed() {
		t.Fatal("Failed() = true after a nil error")
	}

	if code := helpers.ExitCode(); code != helpers.ExitOK {
		t.Fatalf("ExitCode() = %d after a nil error, want %d", code, helpers.ExitOK)
	}

	failures.Report(helpers.NewNonBlocking(errors.New("avatar")))

	if !failures.Failed() {
		t.Fatal("Failed() = false after an error")
	}

	// The error still goes through helpers.Report, with its own severity.
	if code := helpers.ExitCode(); code != helpers.ExitNonBlocking {
		t.Errorf("ExitCode() = %d, want %d", code, helpers.ExitNonBlocking)
	}
}

// A created group whose attributes or avatar sync fails counts as a failure,
// like a project: updateGroupFromSource has to report it.
func TestUpdateGroupFromSourceReportsFailure(t *testing.T) { //nolint:paralleltest // reads the process-wide error tally
	helpers.ResetReported()
	t.Cleanup(helpers.ResetReported)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_ = request

		writer.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(server.Close)

	instance, err := NewGitlabInstance(&GitlabInstanceOpts{
		GitlabURL:  server.URL,
		Role:       RoleDestination,
		MaxRetries: 1,
	})
	if err != nil {
		t.Fatalf("NewGitlabInstance() error = %v", err)
	}

	options := &mirrorcfg.MirroringOptions{}
	destination := &gitlab.Group{ID: 1, Name: "group", FullPath: "group"}

	// In sync, nothing to update: no API call is made.
	if !instance.updateGroupFromSource(instance, &gitlab.Group{Name: "group", FullPath: "group"}, destination, options) {
		t.Error("updateGroupFromSource() = false for a group already in sync, want true")
	}

	// The name differs, so the update is sent and refused.
	if instance.updateGroupFromSource(instance, &gitlab.Group{Name: "renamed", FullPath: "group"}, destination, options) {
		t.Error("updateGroupFromSource() = true after a failed attributes sync, want false")
	}

	if code := helpers.ExitCode(); code == helpers.ExitOK {
		t.Error("ExitCode() = ExitOK, want the attributes sync error reported")
	}
}
