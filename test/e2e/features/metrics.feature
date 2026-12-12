@metrics
Feature: OpenTelemetry metrics
  The metrics are pushed over OTLP/HTTP to the collector the standard OTEL_*
  environment variables point at, one last time before gitlab-sync exits.
  They never change the outcome of the run.

  Background:
    Given an OTLP collector
    And the destination has the group "mirror"
    And the source has the read-only project "team/app" with a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """

  Scenario: a run pushes its metrics to OTEL_EXPORTER_OTLP_ENDPOINT
    Given the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    When I run gitlab-sync
    Then the exit code is 0
    And the collector received "gitlab_sync.entities":
      | gitlab_sync.entity | gitlab_sync.operation | gitlab_sync.outcome | value |
      | project            | create                | success             | 1     |
    And the collector received "gitlab_sync.run.status" with the value 0
    And the collector received "gitlab_sync.run.duration"
    And the collector received no "gitlab_sync.errors"
    And the collector received "gitlab_sync.phase.duration" for the gitlab_sync.phase "fetch, groups, projects"
    And the collector received "http.client.request.duration" for the gitlab_sync.role "source, destination"
    And the collector received "gitlab_sync.git.push.duration" for the gitlab_sync.outcome "success"
    And the metrics have the resource attribute "service.name" "gitlab-sync"
    And the metrics have the resource attribute "gitlab_sync.source.url" "{source_url}"
    And the metrics have the resource attribute "gitlab_sync.destination.url" "{destination_url}"

  Scenario: a project that already exists is counted as synchronized
    Given the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    When I run gitlab-sync
    And I run gitlab-sync
    Then the exit code is 0
    And the collector received "gitlab_sync.entities":
      | gitlab_sync.entity | gitlab_sync.operation | gitlab_sync.outcome | value |
      | project            | sync                  | success             | 1     |

  Scenario: OTEL_EXPORTER_OTLP_METRICS_ENDPOINT is the full URL of the metrics
    Given the environment variable "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT" is "{collector}/v1/metrics"
    When I run gitlab-sync
    Then the exit code is 0
    And the collector received "gitlab_sync.run.status" with the value 0

  Scenario: OTEL_METRICS_EXPORTER is a list, which enables the metrics when it holds otlp
    Given the environment variable "OTEL_METRICS_EXPORTER" is "prometheus, otlp"
    And the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    When I run gitlab-sync
    Then the exit code is 0
    And the collector received "gitlab_sync.run.status" with the value 0

  Scenario Outline: <variable>=<value> disables the metrics, whatever the endpoint
    Given the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    And the environment variable "<variable>" is "<value>"
    When I run gitlab-sync
    Then the exit code is 0
    And the collector received no metrics
    And the destination contains the project "mirror/app"

    Examples:
      | variable              | value   |
      | OTEL_SDK_DISABLED     | true    |
      | OTEL_METRICS_EXPORTER | none    |
      | OTEL_METRICS_EXPORTER | console |

  Scenario: OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES describe the run
    Given the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    And the environment variable "OTEL_SERVICE_NAME" is "nightly-mirror"
    And the environment variable "OTEL_RESOURCE_ATTRIBUTES" is "deployment.environment.name=e2e"
    When I run gitlab-sync
    Then the exit code is 0
    And the metrics have the resource attribute "service.name" "nightly-mirror"
    And the metrics have the resource attribute "deployment.environment.name" "e2e"

  Scenario: a dry run records its phases but no mirrored object
    Given the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    When I run gitlab-sync with "--dry-run"
    Then the exit code is 0
    And the collector received "gitlab_sync.phase.duration" for the gitlab_sync.phase "fetch, dry_run"
    And the collector received no "gitlab_sync.entities"
    And the collector received "gitlab_sync.run.status" with the value 0

  Scenario: --cache-dir lookups and up to date repositories are counted
    Given the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    When I run gitlab-sync with "--cache-dir {cache}"
    Then the collector received "gitlab_sync.git.cache":
      | gitlab_sync.git.cache.result | value |
      | miss                         | 1     |
    And the collector received no "gitlab_sync.git.up_to_date"
    # A branch the source does not hold is deleted by a push, which looks the
    # cache up.
    When the destination project "mirror/app" has the branch "extra" on "main"
    And I run gitlab-sync with "--cache-dir {cache}"
    Then the exit code is 0
    And the collector received "gitlab_sync.git.cache":
      | gitlab_sync.git.cache.result | value |
      | hit                          | 1     |
    # An up to date destination needs none.
    When I run gitlab-sync with "--cache-dir {cache}"
    Then the exit code is 0
    And the collector received no "gitlab_sync.git.cache"
    And the collector received "gitlab_sync.git.up_to_date" with the value 1

  @observed
  Scenario: a failed project creation is counted as a failure
    Given the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    And the destination answers 403 on POST /api/v4/projects
    When I run gitlab-sync
    Then the exit code is 1
    And the collector received "gitlab_sync.entities":
      | gitlab_sync.entity | gitlab_sync.operation | gitlab_sync.outcome | value |
      | project            | create                | failure             | 1     |
    And the collector received "gitlab_sync.run.status" with the value 1
    And the collector received "gitlab_sync.errors" for the gitlab_sync.error.severity "blocking"
    And the collector received "http.client.request.duration" with the http.response.status_code "403"

  @observed
  Scenario: the retried API requests are counted
    Given the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    And the destination answers 503 2 times on GET /api/v4/metadata
    When I run gitlab-sync
    Then the exit code is 0
    And the collector received "gitlab_sync.api.retries":
      | gitlab_sync.role | value |
      | destination      | 2     |
    And the collector received "http.client.request.duration" with the error.type "503"

  Scenario: a collector that cannot be reached does not change the outcome
    Given the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    And the OTLP collector cannot be reached
    When I run gitlab-sync
    Then the exit code is 0
    And the output matches "OpenTelemetry"
    And the destination project "mirror/app" has the same refs as the source project "team/app"
