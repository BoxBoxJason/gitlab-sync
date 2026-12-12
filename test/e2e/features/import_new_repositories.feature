Feature: --import-new-repositories
  The destination imports the repository of a project it creates straight
  from the source, instead of gitlab-sync cloning and pushing it.

  Background:
    Given the destination has the group "mirror"
    And the source has the project "team/app" with a commit on "main"
    And the source project "team/app" has a commit on "feature"
    And the source project "team/app" has the tag "v1" on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """

  Scenario: a new project is imported by the destination, then mirrored as usual
    Given the destination accepts repository imports from its local network
    When I run gitlab-sync with "--import-new-repositories"
    Then the exit code is 0
    And the output matches "The destination imported the repository"
    And the output matches "gitClones.:0,.gitFetches.:0,.gitPushes.:0,"
    And the destination project "mirror/app" has the same branches and tags as the source project "team/app"
    When the source project "team/app" has a commit on "feature"
    And I run gitlab-sync with "--import-new-repositories"
    Then the exit code is 0
    And the output matches "gitClones.:1,.gitFetches.:0,.gitPushes.:1,"
    And the destination project "mirror/app" has the same branches and tags as the source project "team/app"

  # Observed, the source is reached through a proxy on the machine running the
  # tests, which the destination cannot reach: it refuses the import.
  @observed
  Scenario: a refused import falls back to copying the repository
    Given the destination accepts repository imports from its local network
    When I run gitlab-sync with "--import-new-repositories"
    Then the exit code is 0
    And the output matches "The destination did not import the repository, copying it instead"
    And the output matches "gitClones.:1,.gitFetches.:0,.gitPushes.:1,"
    And the destination project "mirror/app" has the same branches and tags as the source project "team/app"

  Scenario: without the option, the repository is copied by gitlab-sync
    When I run gitlab-sync
    Then the exit code is 0
    And the output does not match "imported the repository"
    And the output matches "gitClones.:1,.gitFetches.:0,.gitPushes.:1,"
