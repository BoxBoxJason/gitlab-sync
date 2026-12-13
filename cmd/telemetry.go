package cmd

import (
	"context"
	"time"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/internal/telemetry"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"

	"go.uber.org/zap"
)

// startTelemetry sets up the OpenTelemetry metrics of a mirroring run (a no-op
// unless the OTEL_* environment enables them) and routes the helpers events to
// them. It returns the function to call once the run is over, with the exit code
// derived from the reported errors: it records the run and flushes the metrics.
//
// Metrics never change the outcome of the run: setup and export failures are
// only logged.
func startTelemetry(args *mirrorcfg.ParserArgs) func(int) {
	shutdown, err := telemetry.Setup(context.Background(), telemetry.Options{
		Version:        resolveVersion(),
		SourceURL:      args.SourceGitlabURL,
		DestinationURL: args.DestinationGitlabURL,
	})
	if err != nil {
		zap.L().Warn("OpenTelemetry metrics disabled", zap.Error(err))
	}

	helpers.SetHooks(telemetryHooks())

	startedAt := time.Now()

	return func(code int) {
		telemetry.RecordRun(context.Background(), time.Since(startedAt), code)
		telemetry.Shutdown(shutdown)
	}
}

// telemetryHooks records the errors, git pushes and git cache lookups of the
// helpers package as metrics.
func telemetryHooks() helpers.Hooks {
	return helpers.Hooks{
		OnReport: func(severity helpers.Severity) {
			telemetry.RecordError(errorSeverity(severity))
		},
		OnGitPush: telemetry.RecordGitPush,
		OnCacheLookup: func(result helpers.CacheResult) {
			telemetry.RecordGitCache(string(result))
		},
		OnRepoUpToDate: telemetry.RecordGitUpToDate,
	}
}

// errorSeverity returns the telemetry severity of a reported error.
func errorSeverity(severity helpers.Severity) string {
	if severity == helpers.SeverityBlocking {
		return telemetry.SeverityBlocking
	}

	return telemetry.SeverityNonBlocking
}
