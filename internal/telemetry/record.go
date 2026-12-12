package telemetry

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Attribute keys of the gitlab-sync metrics. They are namespaced, as the
// OpenTelemetry naming guidelines ask for attributes outside the semantic
// conventions (Prometheus turns the dots into underscores).
const (
	// AttrRole tells which GitLab instance a measure is about (source or destination).
	AttrRole = "gitlab_sync.role"
	// AttrEntity is the kind of GitLab object a measure is about.
	AttrEntity = "gitlab_sync.entity"
	// AttrOperation is what the mirroring did with that object.
	AttrOperation = "gitlab_sync.operation"
	// AttrOutcome tells whether the operation succeeded.
	AttrOutcome = "gitlab_sync.outcome"
	// AttrSeverity is the severity of a reported error.
	AttrSeverity = "gitlab_sync.error.severity"
	// AttrPhase is a step of the mirroring run.
	AttrPhase = "gitlab_sync.phase"
	// AttrCacheResult is the result of a git cache lookup.
	AttrCacheResult = "gitlab_sync.git.cache.result"
)

// Names of the gitlab-sync metrics.
const (
	MetricEntities        = "gitlab_sync.entities"
	MetricErrors          = "gitlab_sync.errors"
	MetricPhaseDuration   = "gitlab_sync.phase.duration"
	MetricGitPushDuration = "gitlab_sync.git.push.duration"
	MetricGitCache        = "gitlab_sync.git.cache"
	MetricGitUpToDate     = "gitlab_sync.git.up_to_date"
)

// Values of the entity attribute.
const (
	EntityGroup   = "group"
	EntityProject = "project"
	EntityRelease = "release"
	EntityAsset   = "asset"
	EntityIssue   = "issue"
)

// Values of the operation attribute.
const (
	// OperationCreate means the object did not exist on the destination and was created.
	OperationCreate = "create"
	// OperationSync means the object already existed and was synchronized again.
	OperationSync = "sync"
	// OperationSkip means the object already existed and was left as it is.
	OperationSkip = "skip"
	// OperationDelete means the destination object no longer exists on the source and was deleted.
	OperationDelete = "delete"
)

// Values of the outcome attribute.
const (
	OutcomeSuccess = "success"
	OutcomeFailure = "failure"
)

// Values of the severity attribute.
const (
	SeverityBlocking    = "blocking"
	SeverityNonBlocking = "non_blocking"
)

// Values of the phase attribute.
const (
	// PhaseFetch covers the connection to both instances and the fetch of their groups and projects.
	PhaseFetch = "fetch"
	// PhaseGroups covers the creation of the destination groups.
	PhaseGroups = "groups"
	// PhaseProjects covers the mirroring of the projects (git, attributes, releases, issues).
	PhaseProjects = "projects"
	// PhaseDryRun covers the dry run output.
	PhaseDryRun = "dry_run"
)

// gitDurationBuckets are the bucket boundaries, in seconds, of the git
// durations: from a no-op push to a multi-gigabyte repository.
//
//nolint:gochecknoglobals // read-only bucket boundaries
var gitDurationBuckets = []float64{0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 1800}

// OutcomeOf returns OutcomeSuccess for a nil err, OutcomeFailure otherwise.
func OutcomeOf(err error) string {
	if err == nil {
		return OutcomeSuccess
	}

	return OutcomeFailure
}

// RecordEntity counts one GitLab object the mirroring went through. outcome is
// OutcomeSuccess or OutcomeFailure (see OutcomeOf).
func RecordEntity(entity, operation, outcome string) {
	counter, err := Meter().Int64Counter(MetricEntities,
		metric.WithDescription("GitLab objects (groups, projects, releases, release assets, issues) processed by the mirroring."),
		metric.WithUnit("{entity}"),
	)
	if err != nil {
		logInstrumentError(MetricEntities, err)

		return
	}

	counter.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String(AttrEntity, entity),
		attribute.String(AttrOperation, operation),
		attribute.String(AttrOutcome, outcome),
	))
}

// RecordError counts one reported error. severity is SeverityBlocking or
// SeverityNonBlocking.
func RecordError(severity string) {
	counter, err := Meter().Int64Counter(MetricErrors,
		metric.WithDescription("Errors reported during the mirroring, by severity."),
		metric.WithUnit("{error}"),
	)
	if err != nil {
		logInstrumentError(MetricErrors, err)

		return
	}

	counter.Add(context.Background(), 1, metric.WithAttributes(attribute.String(AttrSeverity, severity)))
}

// RecordPhase records how long a phase of the run took.
func RecordPhase(phase string, duration time.Duration) {
	gauge, err := Meter().Float64Gauge(MetricPhaseDuration,
		metric.WithDescription("Duration of each phase of the last mirroring run."),
		metric.WithUnit("s"),
	)
	if err != nil {
		logInstrumentError(MetricPhaseDuration, err)

		return
	}

	gauge.Record(context.Background(), duration.Seconds(), metric.WithAttributes(attribute.String(AttrPhase, phase)))
}

// TimePhase starts timing phase and returns the function that records it.
func TimePhase(phase string) func() {
	start := time.Now()

	return func() { RecordPhase(phase, time.Since(start)) }
}

// RunPhase runs fn and records its duration as phase.
func RunPhase(phase string, fn func()) {
	end := TimePhase(phase)
	defer end()

	fn()
}

// RecordGitPush records the duration of one git mirror push, which ended with err.
func RecordGitPush(duration time.Duration, err error) {
	histogram, instrumentErr := Meter().Float64Histogram(MetricGitPushDuration,
		metric.WithDescription("Duration of the git pushes to the destination repositories (freemium mirroring)."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(gitDurationBuckets...),
	)
	if instrumentErr != nil {
		logInstrumentError(MetricGitPushDuration, instrumentErr)

		return
	}

	histogram.Record(context.Background(), duration.Seconds(), metric.WithAttributes(attribute.String(AttrOutcome, OutcomeOf(err))))
}

// RecordGitCache counts one lookup of the git repository cache. result is
// hit, miss or invalid.
func RecordGitCache(result string) {
	counter, err := Meter().Int64Counter(MetricGitCache,
		metric.WithDescription("Lookups of the git repository cache (--cache-dir), by result."),
		metric.WithUnit("{lookup}"),
	)
	if err != nil {
		logInstrumentError(MetricGitCache, err)

		return
	}

	counter.Add(context.Background(), 1, metric.WithAttributes(attribute.String(AttrCacheResult, result)))
}

// RecordGitUpToDate counts one repository the mirroring did not transfer because
// the destination already held every source ref.
func RecordGitUpToDate() {
	counter, err := Meter().Int64Counter(MetricGitUpToDate,
		metric.WithDescription("Repositories not transferred because the destination already held every source ref (freemium mirroring)."),
		metric.WithUnit("{repository}"),
	)
	if err != nil {
		logInstrumentError(MetricGitUpToDate, err)

		return
	}

	counter.Add(context.Background(), 1)
}
