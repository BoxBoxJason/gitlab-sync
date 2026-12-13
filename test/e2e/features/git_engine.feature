Feature: --git-engine
  The repositories of a freemium destination are transferred by the git
  executable or by the embedded go-git, with the same result.

  Background:
    Given the destination has the group "mirror"
    And the source has the project "team/app" with a commit on "main"
    And the source project "team/app" has a commit on "feature"
    And the source project "team/app" has the tag "v1" on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """

  Scenario Outline: the <engine> engine copies a repository, then its changes
    When I run gitlab-sync with "--git-engine <engine> --verbose"
    Then the exit code is 0
    And the output matches "Git engine selected.,.engine.:.<engine>."
    And the output matches "gitPushes.:1,"
    And the destination project "mirror/app" has the same branches and tags as the source project "team/app"
    When the source project "team/app" has a commit on "feature"
    And the source project "team/app" has the tag "v2" on "feature"
    And I run gitlab-sync with "--git-engine <engine>"
    Then the exit code is 0
    And the output matches "gitFetches.:0,.gitPushes.:1,"
    And the destination project "mirror/app" has the same branches and tags as the source project "team/app"

    Examples:
      | engine |
      | native |
      | go-git |

  Scenario: the auto engine uses the git executable when there is one
    When I run gitlab-sync with "--verbose"
    Then the exit code is 0
    And the output matches "Git engine selected.,.engine.:.native."

  Scenario: the auto engine falls back to go-git without a git executable
    Given the environment variable "PATH" is ""
    When I run gitlab-sync with "--verbose"
    Then the exit code is 0
    And the output matches "Git engine selected.,.engine.:.go-git."
    And the destination project "mirror/app" has the same branches and tags as the source project "team/app"

  Scenario: the native engine refuses to start without a git executable
    Given the environment variable "PATH" is ""
    When I run gitlab-sync with "--git-engine native"
    Then the exit code is 1
    And the output matches "Invalid --git-engine: no git executable"

  Scenario: an unknown engine is refused
    When I run gitlab-sync with "--git-engine libgit2"
    Then the exit code is 1
    And the output matches "Invalid --git-engine: unknown git engine .*libgit2"

  Scenario: the engine can be chosen through the environment
    Given the environment variable "GITLAB_SYNC_GIT_ENGINE" is "go-git"
    When I run gitlab-sync with "--verbose"
    Then the exit code is 0
    And the output matches "Git engine selected.,.engine.:.go-git."
