Feature: prune_destination_refs
  A Community Edition destination ends up an exact copy of the source: the
  branches and tags the source does not hold are deleted, unless the mapping
  asks to keep them.

  Background:
    Given the destination has the group "mirror"
    And the source has the project "team/app" with a commit on "main"
    And the source project "team/app" has a commit on "old-branch"
    And the source project "team/app" has the tag "v1" on "main"

  Scenario Outline: the destination-only refs are deleted (<option>)
    Given the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"<option>}}}
      """
    When I run gitlab-sync
    And the destination project "mirror/app" has the branch "local" on "main"
    And the destination project "mirror/app" has the tag "local-v1" on "main"
    And the source project "team/app" no longer has the branch "old-branch"
    And the source project "team/app" no longer has the tag "v1"
    And I run gitlab-sync
    Then the exit code is 0
    And the destination project "mirror/app" has the same refs as the source project "team/app"
    And the destination project "mirror/app" contains no ref "refs/heads/local"
    And the destination project "mirror/app" contains no ref "refs/tags/local-v1"
    And the destination project "mirror/app" contains no ref "refs/heads/old-branch"
    And the destination project "mirror/app" contains no ref "refs/tags/v1"

    Examples:
      | option                             |
      |                                    |
      | , "prune_destination_refs": true   |

  Scenario: the destination-only refs are kept when asked to
    Given the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app", "prune_destination_refs": false}}}
      """
    When I run gitlab-sync
    And the destination project "mirror/app" has the branch "local" on "main"
    And the destination project "mirror/app" has the tag "local-v1" on "main"
    And the source project "team/app" has a commit on "main"
    And the source project "team/app" has a commit on "new-branch"
    And the source project "team/app" no longer has the branch "old-branch"
    And the source project "team/app" no longer has the tag "v1"
    And I run gitlab-sync
    Then the exit code is 0
    And the destination project "mirror/app" contains the ref "refs/heads/new-branch"
    And the destination project "mirror/app" contains the ref "refs/heads/local"
    And the destination project "mirror/app" contains the ref "refs/tags/local-v1"
    And the destination project "mirror/app" contains the ref "refs/heads/old-branch"
    And the destination project "mirror/app" contains the ref "refs/tags/v1"

  Scenario: a group gives the option to the projects it mirrors
    Given the mirror mapping:
      """
      {"groups": {"{source}/team": {"destination_path": "{destination}/team", "prune_destination_refs": false}}}
      """
    When I run gitlab-sync
    And the destination project "team/app" has the branch "local" on "main"
    And the source project "team/app" no longer has the branch "old-branch"
    And I run gitlab-sync
    Then the exit code is 0
    And the destination project "team/app" contains the ref "refs/heads/local"
    And the destination project "team/app" contains the ref "refs/heads/old-branch"
