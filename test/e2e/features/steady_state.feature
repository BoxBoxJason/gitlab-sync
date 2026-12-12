@budget
Feature: Synchronizing an unchanged mapping again is cheap
  A run over a mapping where nothing changed since the previous run is what a
  scheduled synchronization does most of the time. These scenarios bound what
  such a run sends to each instance: a budget that has to grow is a change that
  makes every scheduled run more expensive.

  The run summary logged at the end of every run gives the same figures.

  @observed
  Scenario: an unchanged project with issues, releases and ownership
    Given the destination has the group "mirror"
    And the source has the project "team/app" with a commit on "main"
    And the source project "team/app" has the release "v1.0.0"
    And the source project "team/app" has the opened issue "First issue"
    And the source project "team/app" has the closed issue "Second issue"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app", "mirror_issues": true, "mirror_releases": true, "claim_ownership": true}}}
      """
    When I run gitlab-sync
    And I run gitlab-sync
    Then the exit code is 0
    And the stderr matches "Run summary"
    And the destination project "mirror/app" contains the release "v1.0.0"
    And the destination project "mirror/app" has 2 issues
    And run 2 downloaded nothing from the source
    And run 2 pushed nothing to the destination
    And run 2 sent at most 3 API requests to the source
    And run 2 sent at most 6 API requests to the destination
    And the destination received no write request

  @observed
  Scenario: an unchanged group of projects
    Given the destination has the group "mirror"
    And the source has the project "team/one" with a commit on "main"
    And the source has the project "team/two" with a commit on "main"
    And the source has the project "team/sub/three" with a commit on "main"
    And the mirror mapping:
      """
      {"groups": {"{source}/team": {"destination_path": "{destination}/mirror/team"}}}
      """
    When I run gitlab-sync
    And I run gitlab-sync
    Then the exit code is 0
    And the destination project "mirror/team/sub/three" has the same refs as the source project "team/sub/three"
    And run 2 downloaded nothing from the source
    And run 2 pushed nothing to the destination
    And the stderr matches "gitUpToDate.:3,"
    And run 2 sent at most 2 API requests to the source
    And run 2 sent at most 4 API requests to the destination
    And the destination received no write request

  @observed
  Scenario: an unchanged project with a warm cache transfers no git data
    Given the destination has the group "mirror"
    And the source has the project "team/app" with a commit on "main"
    And the source project "team/app" has a commit on "feature"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """
    When I run gitlab-sync with "--cache-dir {cache}"
    And I run gitlab-sync with "--cache-dir {cache}"
    Then the exit code is 0
    And the destination project "mirror/app" has the same refs as the source project "team/app"
    And run 2 downloaded nothing from the source
    And run 2 pushed nothing to the destination
