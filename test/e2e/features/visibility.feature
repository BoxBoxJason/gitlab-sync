Feature: visibility
  The visibility option decides how visible the destination project is,
  whatever the visibility of the source. Without it, the destination project
  is as visible as the source one.

  Background:
    Given the destination has the group "mirror"

  Scenario Outline: the destination project is <visibility>
    Given the source has the project "team/app" with:
      | visibility | private |
    And the source project "team/app" has a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app", "visibility": "<visibility>"}}}
      """
    When I run gitlab-sync
    Then the exit code is 0
    And the destination project "mirror/app" has the visibility "<visibility>"

    Examples:
      | visibility |
      | public     |
      | internal   |
      | private    |

  Scenario: without the option the destination project is as visible as the source
    Given the source has the project "team/app" with:
      | visibility | private |
    And the source project "team/app" has a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """
    When I run gitlab-sync
    Then the exit code is 0
    And the destination project "mirror/app" has the visibility "private"

  Scenario: changing the option changes the destination project
    Given the source has the read-only project "team/app" with a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app", "visibility": "internal"}}}
      """
    When I run gitlab-sync
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app", "visibility": "private"}}}
      """
    And I run gitlab-sync
    Then the exit code is 0
    And the destination project "mirror/app" has the visibility "private"

  Scenario: a group gives its visibility to the projects it mirrors
    Given the source has the project "team/app" with:
      | visibility | private |
    And the source project "team/app" has a commit on "main"
    And the source group "team" has an avatar
    And the mirror mapping:
      """
      {"groups": {"{source}/team": {"destination_path": "{destination}/team", "visibility": "private"}}}
      """
    When I run gitlab-sync
    Then the exit code is 0
    And the destination project "team/app" has the visibility "private"

  @observed
  Scenario: an unknown visibility is refused
    Given the source has the read-only project "team/app" with a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app", "visibility": "secret"}}}
      """
    When I run gitlab-sync
    Then the exit code is 1
    And the output matches "invalid project visibility: secret"
    And the destination received no write request

  @observed
  Scenario: mirroring a group never changes the source
    Given the source has the project "team/app" with:
      | visibility | private |
    And the source project "team/app" has a commit on "main"
    And the source group "team" has an avatar
    And the mirror mapping:
      """
      {"groups": {"{source}/team": {"destination_path": "{destination}/team", "visibility": "private"}}}
      """
    When I run gitlab-sync
    Then the exit code is 0
    And the source group "team" is still public
    And the source received no write request
