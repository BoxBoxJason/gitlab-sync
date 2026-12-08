// Package telemetry wires the OpenTelemetry metrics SDK for gitlab-sync.
//
// Metrics are opt-in and configured only through the standard OTEL_*
// environment variables: they are exported over OTLP/HTTP (http/protobuf,
// the only protocol shipped) when an OTLP endpoint is set (OTEL_EXPORTER_OTLP_ENDPOINT or
// OTEL_EXPORTER_OTLP_METRICS_ENDPOINT) or when OTEL_METRICS_EXPORTER=otlp.
// Otherwise the global no-op MeterProvider stays in place and recording a
// metric costs nothing.
//
// Telemetry never changes the outcome of a run: export failures are logged as
// a warning and are not reported through helpers.Report.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.uber.org/zap"
)

const (
	// ScopeName is the instrumentation scope of every gitlab-sync instrument.
	ScopeName = "github.com/boxboxjason/gitlab-sync"
	// ServiceName is the default service.name resource attribute
	// (OTEL_SERVICE_NAME / OTEL_RESOURCE_ATTRIBUTES take precedence).
	ServiceName = "gitlab-sync"

	// ProtocolHTTPProtobuf is the only OTLP protocol the metrics are exported with.
	ProtocolHTTPProtobuf = "http/protobuf"

	// ShutdownTimeout bounds the final flush done before the process exits.
	ShutdownTimeout = 10 * time.Second

	// AttrSourceURL is the resource attribute holding the source instance URL.
	AttrSourceURL = "gitlab_sync.source.url"
	// AttrDestinationURL is the resource attribute holding the destination instance URL.
	AttrDestinationURL = "gitlab_sync.destination.url"
)

// Options describes the run being instrumented.
type Options struct {
	Version        string
	SourceURL      string
	DestinationURL string
}

// ShutdownFunc flushes the pending metrics and releases the exporter.
type ShutdownFunc func(context.Context) error

func noopShutdown(context.Context) error { return nil }

// Enabled reports whether the OTEL_* environment asks for OTLP metrics.
func Enabled() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OTEL_SDK_DISABLED")), "true") {
		return false
	}

	exporters := strings.ToLower(strings.TrimSpace(os.Getenv("OTEL_METRICS_EXPORTER")))
	if exporters == "" {
		return strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT")) != "" ||
			strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")) != ""
	}

	// OTEL_METRICS_EXPORTER is a comma-separated list: only "otlp" is shipped,
	// the others ("none", console, prometheus, ...) are ignored.
	for exporter := range strings.SplitSeq(exporters, ",") {
		if strings.TrimSpace(exporter) == "otlp" {
			return true
		}
	}

	return false
}

// Setup installs the global MeterProvider when metrics are enabled and
// returns the function that flushes and stops it. When metrics are disabled
// it does nothing and returns a no-op ShutdownFunc. On error it returns a nil
// ShutdownFunc, which Shutdown accepts.
func Setup(ctx context.Context, opts Options) (ShutdownFunc, error) {
	if !Enabled() {
		zap.L().Debug("OpenTelemetry metrics disabled by the OTEL_* environment (no OTLP endpoint or exporter, or OTEL_SDK_DISABLED)")

		return noopShutdown, nil
	}

	warnUnsupportedProtocol()

	// Endpoint, headers, timeout, compression and TLS come from the
	// OTEL_EXPORTER_OTLP_* variables.
	exporter, err := otlpmetrichttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create the OTLP/HTTP metrics exporter: %w", err)
	}

	res := newResource(ctx, opts)

	provider := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		// The interval and timeout honour OTEL_METRIC_EXPORT_INTERVAL / _TIMEOUT.
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exporter)),
	)

	otel.SetErrorHandler(newErrorHandler())
	otel.SetMeterProvider(provider)

	zap.L().Info("OpenTelemetry metrics enabled", zap.String("protocol", ProtocolHTTPProtobuf))

	return provider.Shutdown, nil
}

// Meter returns the gitlab-sync meter from the global MeterProvider. Instruments
// created before Setup are delegated to the real provider once it is installed.
func Meter() metric.Meter {
	return otel.Meter(ScopeName)
}

// Shutdown runs shutdown with ShutdownTimeout and logs a failure as a warning:
// a collector that cannot be reached never fails the run. A nil shutdown does
// nothing.
func Shutdown(shutdown ShutdownFunc) {
	if shutdown == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
	defer cancel()

	err := shutdown(ctx)
	if err != nil {
		zap.L().Warn("Failed to flush the OpenTelemetry metrics", zap.Error(err))
	}
}

// newResource describes the run: service, version and instance URLs, overridden
// by OTEL_SERVICE_NAME / OTEL_RESOURCE_ATTRIBUTES. When part of it cannot be
// detected, what was detected is still used.
func newResource(ctx context.Context, opts Options) *resource.Resource {
	attrs := []attribute.KeyValue{semconv.ServiceName(ServiceName)}
	if opts.Version != "" {
		attrs = append(attrs, semconv.ServiceVersion(opts.Version))
	}

	if u := redactURL(opts.SourceURL); u != "" {
		attrs = append(attrs, attribute.String(AttrSourceURL, u))
	}

	if u := redactURL(opts.DestinationURL); u != "" {
		attrs = append(attrs, attribute.String(AttrDestinationURL, u))
	}

	// Later options win: OTEL_SERVICE_NAME / OTEL_RESOURCE_ATTRIBUTES override our defaults.
	res, err := resource.New(ctx,
		resource.WithTelemetrySDK(),
		resource.WithAttributes(attrs...),
		resource.WithFromEnv(),
	)
	if err != nil {
		zap.L().Warn("Incomplete OpenTelemetry resource", zap.Error(err))
	}

	return res
}

// redactURL drops any credentials, query and fragment from raw so it is safe to
// export as a resource attribute.
func redactURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return ""
	}

	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""

	return parsed.String()
}

// protocolSetting is an OTLP protocol and the environment variable setting it.
type protocolSetting struct {
	variable string
	protocol string
}

// requestedProtocol returns the OTLP protocol the environment asks for
// (OTEL_EXPORTER_OTLP_METRICS_PROTOCOL, then OTEL_EXPORTER_OTLP_PROTOCOL), or
// an empty setting when none does.
func requestedProtocol() protocolSetting {
	for _, name := range []string{"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "OTEL_EXPORTER_OTLP_PROTOCOL"} {
		protocol := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
		if protocol != "" {
			return protocolSetting{variable: name, protocol: protocol}
		}
	}

	return protocolSetting{}
}

// warnUnsupportedProtocol warns when the environment asks for an OTLP protocol
// other than http/protobuf. Only the OTLP/HTTP exporter is shipped (the gRPC
// one would double the binary size), so the metrics go over http/protobuf
// anyway, and a collector endpoint on its gRPC port would reject them.
func warnUnsupportedProtocol() {
	setting := requestedProtocol()
	if setting.protocol == "" || setting.protocol == ProtocolHTTPProtobuf {
		return
	}

	zap.L().Warn("Unsupported OTLP protocol, the metrics are exported over "+ProtocolHTTPProtobuf+
		": point the endpoint at the OTLP/HTTP port of the collector (4318 by default), not its gRPC port (4317)",
		zap.String("variable", setting.variable), zap.String("protocol", setting.protocol))
}

// errorHandler logs the first OpenTelemetry error as a warning and the
// following ones at debug level, so an unreachable collector does not flood
// the logs.
type errorHandler struct {
	warned atomic.Bool
}

func newErrorHandler() *errorHandler { return &errorHandler{} }

// Handle implements otel.ErrorHandler.
func (h *errorHandler) Handle(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}

	if h.warned.CompareAndSwap(false, true) {
		zap.L().Warn("OpenTelemetry export error (further errors are logged at debug level)", zap.Error(err))

		return
	}

	zap.L().Debug("OpenTelemetry export error", zap.Error(err))
}
