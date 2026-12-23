# The opened protection rules are restored

## Statement

1. A rule that may allow force pushes because of the run is left to restore until its restoration is attempted.
2. Once `restoreProject` returned, every rule opened for the project is restored, or the error it returned names the rule. Once `interrupt` returned, the same goes for every rule opened during the run, and no rule opens after it.
3. A push with a gate restores it once, after the push, whether the push succeeded, failed or panicked.

Code: `open`, `restoreProject` and `interrupt` in `internal/mirroring/protected_branches_restore.go`, `pushThroughGate` in `pkg/helpers/git_rewrites.go`.

Not covered: a process killed (`SIGKILL`, second signal, crash), and someone else editing the rules during the run.

## Proof

1. `open` records the rule before it sends the request. It only forgets it when GitLab refused the change and a new read shows that the rule refuses force pushes, or does not exist.
2. `open`, `restoreProject` and `interrupt` hold one lock during their requests, so they follow each other. `restoreRules` goes through every recorded rule it selects, and records an error in `failures` for each one it could not change. `interrupt` returns all of `failures`, so it does not depend on the callers of `restoreProject` having reported theirs. It sets `interrupted` with the lock held, and `open` reads it with the lock held before anything else.
3. `Restore` is deferred in the function that calls `push`, and nothing returns between `Open` and that function. ∎

## Check

`mirroring_proof_test.go` runs 300 rounds of 4 projects that open, push and restore 2 rules each, three quarters of them interrupted at a random time. The server refuses requests, and fails before or after applying them. In the end every rule that allows force pushes must be named by an error of `restoreProject`, or by the error of `interrupt` alone in an interrupted run. None may open after the interruption.

`helpers_proof_test.go` runs `pushThroughGate` with every combination of failing steps, and with a push that panics.
