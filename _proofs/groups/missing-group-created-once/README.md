# A missing parent group is created once

## Statement

Concurrent callers of `EnsureParentNamespaceID` create a missing group at most once.

Code: `EnsureParentNamespaceID` and `ensureGroup` in `internal/mirroring/namespaces.go`.

Assumes nothing else creates the group during the run, and that a failed creation left no group.

## Proof

`ensureGroup` only runs with `muEnsureGroups` held, so its calls follow each other. It creates a group only when it is neither in the cache nor on the instance, and stores it in the cache, from which nothing is removed, before the mutex is released. Every later call finds it there. The read made without the mutex only returns a group already stored. ∎

## Check

200 rounds of up to 8 concurrent callers share two missing parents, on a server that refuses a quarter of the creations. No creation may be refused because the path is taken, and every caller that succeeds must get the ID of the group.
