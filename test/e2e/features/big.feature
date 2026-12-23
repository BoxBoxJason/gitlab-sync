Feature: Big instances are never listed globally
  gitlab-sync asks the GraphQL API for the mapped groups and projects only,
  whatever the size of the instance. When the GraphQL API cannot answer, the
  run stops before changing anything.

  @observed
  Scenario: the mapped projects are read through the GraphQL API
    Given the destination has the group "mirror"
    And the source has the read-only project "team/app" with a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """
    When I run gitlab-sync
    Then the exit code is 0
    And the destination contains the project "mirror/app"
    And the source received a POST request on "/api/graphql"
    And the source received no GET request on "/api/v4/projects"
    And the destination received a POST request on "/api/graphql"
    And the destination received no GET request on "/api/v4/projects"
    And the destination received no GET request on "/api/v4/groups"

  @observed @alone
  Scenario: the projects of a group are read page by page
    Given the destination has the group "mirror"
    And the source has 101 projects under "big"
    And the mirror mapping:
      """
      {"groups": {"{source}/big": {"destination_path": "{destination}/mirror/big"}}}
      """
    When I run gitlab-sync with "--dry-run"
    Then the exit code is 0
    And the source received no GET request on "/api/v4/projects"
    And the source received no GET request on "/api/v4/groups/*/projects"
    And the source received 2 POST requests on "/api/graphql"
    And the stdout matches "{source}/big/project-001 .*-> {destination}/mirror/big/project-001"
    And the stdout matches "{source}/big/project-101 .*-> {destination}/mirror/big/project-101"

  @observed
  Scenario Outline: without the GraphQL API of the <role>, nothing is mirrored
    Given the destination has the group "mirror"
    And the source has the project "team/app" with a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """
    And the <role> answers 404 on POST /api/graphql
    When I run gitlab-sync
    Then the exit code is 1
    And the output matches "failed to find the groups and projects of the <role> GitLab instance"
    And the destination received no write request

    Examples:
      | role        |
      | source      |
      | destination |
