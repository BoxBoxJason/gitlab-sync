Feature: --cache-dir and --cache-max-age
  The clones of the source repositories can be kept between runs, so that the
  next run only fetches what changed.

  Background:
    Given the destination has the group "mirror"
    And the source has the project "team/app" with a commit on "main"
    And the source project "team/app" has a commit on "main"
    And the source project "team/app" has a commit on "feature"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """

  @observed
  Scenario: a second run fetches less thanks to the cache
    When I run gitlab-sync with "--cache-dir {cache}"
    And the source project "team/app" has a commit on "main"
    And I run gitlab-sync with "--cache-dir {cache}"
    Then the exit code is 0
    And the file "{cache}" exists
    And run 2 downloaded less from the source than run 1
    And the destination project "mirror/app" has the same refs as the source project "team/app"

  @observed
  Scenario: without the cache, every run that has something to copy fetches everything
    When I run gitlab-sync
    And the source project "team/app" has a commit on "main"
    And I run gitlab-sync
    Then the exit code is 0
    And run 2 downloaded at least as much from the source as run 1
    And "{cache}" does not exist

  @observed
  Scenario: a run over an unchanged repository neither fetches nor pushes, with or without the cache
    When I run gitlab-sync with "--cache-dir {cache}"
    And I run gitlab-sync with "--cache-dir {cache}"
    And I run gitlab-sync
    Then the exit code is 0
    And run 2 downloaded nothing from the source
    And run 2 pushed nothing to the destination
    And run 3 downloaded nothing from the source
    And run 3 pushed nothing to the destination
    And the stderr matches "gitUpToDate.:1,"

  @observed
  Scenario: a cache entry older than --cache-max-age is evicted
    When I run gitlab-sync with "--cache-dir {cache}"
    And the source project "team/app" has a commit on "main"
    And I run gitlab-sync with "--cache-dir {cache} --cache-max-age 1ns"
    Then the exit code is 0
    And run 2 downloaded at least as much from the source as run 1
    And the stderr matches "Removing an expired cache entry"
