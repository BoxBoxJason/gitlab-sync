# The catalog settles before the releases

## Statement

`UpdateProjectFromSource` sends no request about the releases to mirror before the CI/CD catalog request returned, successfully or not. GitLab refuses the releases of a project left in the catalog.

Code: `UpdateProjectFromSource` in `internal/mirroring/projects_update.go`. The snapshot of the destination releases it takes first, when release assets are mirrored, only reads.

## Proof

`waitGroup` counts the catalog task before it starts, and that task calls `Done` after `SyncCICDCatalog` returned, so after its request was answered or failed. `MirrorReleases` is called after `Wait`, which returns once every task called `Done`. ∎

## Check

60 runs take a project out of the catalog with random delays on the catalog and attribute requests, and a catalog request that succeeds or is refused. The server must have handled the catalog request before any request about releases, and one release must be created.
