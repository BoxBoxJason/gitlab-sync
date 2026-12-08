@metrics
Feature: OpenTelemetry metrics of the groups
  A group is counted once per run: created, or skipped when it already exists.
  Like a project, a created group whose attributes or avatar could not be
  synchronized counts as a failure.

  Background:
    Given an OTLP collector
    And the environment variable "OTEL_EXPORTER_OTLP_ENDPOINT" is "{collector}"
    And the source has the project "team/a" with a commit on "main"
    And the source group "team" has an avatar
    And the mirror mapping:
      """
      {"groups": {"{source}/team": {"destination_path": "{destination}/team"}}}
      """

  Scenario: a created group is counted, then skipped on the next run
    When I run gitlab-sync
    Then the exit code is 0
    And the destination group "team" has the avatar of the source group "team"
    And the collector received "gitlab_sync.entities":
      | gitlab_sync.entity | gitlab_sync.operation | gitlab_sync.outcome | value |
      | group              | create                | success             | 1     |
      | project            | create                | success             | 1     |
    When I run gitlab-sync
    Then the exit code is 0
    And the collector received "gitlab_sync.entities":
      | gitlab_sync.entity | gitlab_sync.operation | gitlab_sync.outcome | value |
      | group              | skip                  | success             | 1     |
      | project            | sync                  | success             | 1     |

  @observed
  Scenario: a created group whose avatar cannot be uploaded is counted as a failure
    Given the destination answers 403 on PUT /api/v4/groups/*
    When I run gitlab-sync
    Then the exit code is 2
    And the destination contains the group "team"
    And the collector received "gitlab_sync.entities":
      | gitlab_sync.entity | gitlab_sync.operation | gitlab_sync.outcome | value |
      | group              | create                | failure             | 1     |
      | project            | create                | success             | 1     |
    And the collector received "gitlab_sync.run.status" with the value 2
    And the collector received "gitlab_sync.errors" for the gitlab_sync.error.severity "non_blocking"
