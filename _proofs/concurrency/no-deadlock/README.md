# The tasks of a run never deadlock

## Statement

Repository, asset, group, API and interruption tasks always end, whatever the bounds, as long as the servers answer. This holds when the source and destination share their API slots.

Code: `limitConcurrency` in `internal/mirroring/limit.go`, `open` in `protected_branches_restore.go`, and the callers below.

## Proof

Each task takes the resources in this order, and holds the earlier ones while it waits for the later:

| Task | Takes |
|---|---|
| Repository (`MirrorRepo`) | cache entry lock, then a probe slot (an API slot) that it releases, then a git slot, the lock of the opened protections, an API slot |
| Asset (`copyReleaseAssetFile`) | asset slot, API slot |
| Group (`EnsureParentNamespaceID`) | `muEnsureGroups`, API slot |
| Interruption (`interrupt`) | lock of the opened protections, API slot |
| API request | API slot |

The order cache entry, git slot, protections, API slot is the same for every task, and the asset slot and `muEnsureGroups` only come before an API slot. So there is no cycle of tasks waiting for each other.

The API slot comes last: `limitedTransport` takes it around a single HTTP round trip and its answer, and a probe around two ref listings. Neither waits for another resource, so the slot is released, and by induction along the order every other resource is. ∎

## Check

40 rounds run two repositories sharing a cache entry, two assets, two groups, two API requests and an interruption at random times, with one slot of each bound and one server for both roles. All tasks must end within a minute, with one API request in flight at most.
