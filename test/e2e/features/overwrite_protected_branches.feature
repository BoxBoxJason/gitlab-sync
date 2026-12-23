Feature: --overwrite-protected-branches
  GitLab refuses a push that rewrites or deletes a protected branch, along with
  everything else it carries. With the option such a push goes through, and the
  branch protections of the destination are the same before and after it.

  Background:
    Given the destination has the group "mirror"
    And the source has the project "team/app" with a commit on "main"
    And the source project "team/app" has a commit on "release/1"
    And the source project "team/app" has the tag "v1" on "main"
    And the destination has the project "mirror/app" with a commit on "main"
    And the destination project "mirror/app" protects "main", where maintainers can push
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """

  Scenario Outline: diverged and stale protected branches (<engine>)
    Given the destination project "mirror/app" has a commit on "release/1"
    And the destination project "mirror/app" has a commit on "stale"
    And the destination project "mirror/app" protects "release/*", where developers can push
    And the destination project "mirror/app" protects "stale", where maintainers can push
    And the destination project "mirror/app" protects "unrelated", where no one can push
    And the branch protections of the destination project "mirror/app" are known
    And gitlab-sync runs on the destination as a maintainer of the group "mirror"
    When I run gitlab-sync with "--overwrite-protected-branches --git-engine <engine>"
    Then the exit code is 0
    And the destination project "mirror/app" has the same refs as the source project "team/app"
    And the branch protections of the destination project "mirror/app" have not changed

    Examples:
      | engine |
      | native |
      | go-git |

  Scenario: the protections are restored when GitLab refuses the push
    Given the destination project "mirror/app" has a commit on "release/1"
    And the destination project "mirror/app" protects "release/1", where no one can push
    And the destination project "mirror/app" has a commit on "stale"
    And the destination project "mirror/app" protects "stale", where maintainers can push
    And the branch protections of the destination project "mirror/app" are known
    When I run gitlab-sync with "--overwrite-protected-branches"
    Then the exit code is not 0
    And the output matches "failed to mirror project repository {source}/team/app"
    And the destination project "mirror/app" contains no ref "refs/tags/v1"
    And the destination project "mirror/app" contains the ref "refs/heads/stale"
    And the branch protections of the destination project "mirror/app" have not changed

  Scenario Outline: a stale protected branch whose name conflicts with a new branch (<engine>)
    Given the destination project "mirror/app" has a commit on "release"
    And the destination project "mirror/app" protects "release", where maintainers can push
    And the branch protections of the destination project "mirror/app" are known
    When I run gitlab-sync with "--overwrite-protected-branches --git-engine <engine>"
    Then the exit code is 0
    And the destination project "mirror/app" has the same refs as the source project "team/app"
    And the branch protections of the destination project "mirror/app" have not changed

    Examples:
      | engine |
      | native |
      | go-git |

  @observed
  Scenario: a push that rewrites nothing leaves the protections alone
    When I run gitlab-sync with "--overwrite-protected-branches"
    Then the destination received 2 PATCH requests on "/api/v4/projects/*/protected_branches/main"
    When the source project "team/app" has a commit on "main"
    And I run gitlab-sync with "--overwrite-protected-branches"
    Then the exit code is 0
    And the destination project "mirror/app" has the same refs as the source project "team/app"
    And the destination received no PATCH request on "/api/v4/projects/*/protected_branches/main"
