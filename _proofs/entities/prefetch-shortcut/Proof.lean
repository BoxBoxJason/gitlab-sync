/-!
`entitiesInSync` answers true exactly when `mirrorProjectEntities` would create
nothing, so taking the shortcut changes no write.

Assumes the prefetched keys are those the REST listings return.
-/

variable {Key : Type} [DecidableEq Key]

def inSync (source destination : List Key) : Bool := source.all (· ∈ destination)

def created (source destination : List Key) : List Key := source.filter (· ∉ destination)

theorem shortcut_iff_nothing_created (source destination : List Key) :
    inSync source destination = true ↔ created source destination = [] := by
  simp [inSync, created, List.filter_eq_nil_iff]
