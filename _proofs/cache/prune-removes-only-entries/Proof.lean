/-!
Every directory `Prune` removes carries a mark of the cache.

Model: a directory below the cache root is described by its name ending in
`.git`, its last used marker, the lock file next to it, and whether it expired.
`removed` is `entries` followed by `pruneEntry`.
-/

structure Directory where
  gitSuffix : Bool
  marker : Bool
  lockFile : Bool
  expired : Bool

def isCacheEntry (d : Directory) : Bool := d.marker || d.lockFile

def removed (dirs : List Directory) : List Directory :=
  (dirs.filter fun d => d.gitSuffix && isCacheEntry d).filter (·.expired)

theorem prune_removes_only_entries (dirs : List Directory) (d : Directory)
    (h : d ∈ removed dirs) : d.marker = true ∨ d.lockFile = true := by
  have entry := (List.mem_filter.mp (List.mem_filter.mp h).1).2
  simpa [isCacheEntry] using (Bool.and_eq_true_iff.mp entry).2

theorem unmarked_is_kept (dirs : List Directory) (d : Directory)
    (marker : d.marker = false) (lockFile : d.lockFile = false) : d ∉ removed dirs := by
  intro h
  cases prune_removes_only_entries dirs d h <;> simp_all
