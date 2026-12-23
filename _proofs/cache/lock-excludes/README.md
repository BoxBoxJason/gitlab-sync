# One process at a time holds a cache entry

## Statement

1. Two processes never hold the lock of an entry at once.
2. A process that exited, however it did, holds nothing. A released lock is free at once.

Code: `acquireFileLock` and `release` in `pkg/helpers/gitcache_lock.go`, `lockFile` in `gitcache_lock_unix.go` and `gitcache_lock_windows.go`.

Assumes `flock` and `LockFileEx` are exclusive on the filesystem of the cache, and that the system releases them when the file is closed.

## Proof

1. `acquireFileLock` only returns a lock after `lockFile` succeeded on the open file. That lock is exclusive between open files of one file. The lock file is never removed or replaced, so every process opens the same one.
2. The lock belongs to the open file, which the system closes when the process exits. `release` unlocks before it closes, so a child process that inherited the file does not extend the lock. ∎

## Check

8 rounds of 8 processes contend for one lock file, half of them killed while they hold it. Each holder writes its process ID to a shared file, and must still find it there before releasing. After each round the lock must be free, then exclusive, then free again once released. The Windows variant is only checked when the check runs on Windows.
