Feature: Big instances are never listed globally
  gitlab-sync asks the GraphQL API for the mapped groups and projects only,
  whatever the size of the instance. When the GraphQL API cannot answer, it
  falls back to the REST API: --source-big and --destination-big then tell it
  not to list every project of an instance, which would take forever, but to
  ask for the mapped ones.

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

  @observed
  Scenario: without the GraphQL API, a small source is listed once
    Given the destination has the group "mirror"
    And the source has the read-only project "team/app" with a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """
    And the source answers 404 on POST /api/graphql
    When I run gitlab-sync
    Then the exit code is 0
    And the destination contains the project "mirror/app"
    And the source received a GET request on "/api/v4/projects"
    And the output matches "listing them through the REST API instead"

  @observed
  Scenario: without the GraphQL API, a big source gets its projects one by one
    Given the destination has the group "mirror"
    And the source has the read-only project "team/app" with a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """
    And the source answers 404 on POST /api/graphql
    When I run gitlab-sync with "--source-big"
    Then the exit code is 0
    And the destination contains the project "mirror/app"
    And the source received no GET request on "/api/v4/projects"
    And the source received a GET request on "/api/v4/projects/{source}/team/app"

  @observed
  Scenario: without the GraphQL API, a big destination gets its projects one by one
    Given the destination has the project "mirror/app"
    And the source has the read-only project "team/app" with a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """
    And the destination answers 404 on POST /api/graphql
    When I run gitlab-sync with "--destination-big"
    Then the exit code is 0
    And the destination project "mirror/app" has the same refs as the source project "team/app"
    And the destination received no GET request on "/api/v4/projects"
    And the destination received a GET request on "/api/v4/projects/{destination}/mirror/app"

  Scenario: a big destination without the project yet is not an error
    Given the destination has the group "mirror"
    And the source has the read-only project "team/app" with a commit on "main"
    And the mirror mapping:
      """
      {"projects": {"{source}/team/app": {"destination_path": "{destination}/mirror/app"}}}
      """
    When I run gitlab-sync with "--destination-big"
    Then the destination contains the project "mirror/app"
    And the exit code is 0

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
    # The same through the REST API, when the GraphQL API cannot answer.
    Given the source answers 404 on POST /api/graphql
    When I run gitlab-sync with "--source-big --dry-run"
    Then the exit code is 0
    And the source received no GET request on "/api/v4/projects"
    And the source received 2 GET requests on "/api/v4/groups/*/projects"
    And the source received a GET request on "/api/v4/groups/*/projects" with the query "per_page=100"
    And the source received a GET request on "/api/v4/groups/*/projects" with the query "page=2"
    And the stdout matches "{source}/big/project-001 .*-> {destination}/mirror/big/project-001"
    And the stdout matches "{source}/big/project-101 .*-> {destination}/mirror/big/project-101"
