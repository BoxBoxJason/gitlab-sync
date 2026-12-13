/-!
When `entitiesInSync` answers true, `MirrorIssues` and the release mirroring
would neither create nor close anything, so taking the shortcut changes no write.

`closed` are the titles of the closed source entities and `open_` those of the
open destination ones, both empty for releases. Assumes the prefetched keys are
those the REST listings return.
-/

variable {Key : Type} [DecidableEq Key]

def inSync (source destination closed open_ : List Key) : Bool :=
  source.all (· ∈ destination) && closed.all (· ∉ open_)

def created (source destination : List Key) : List Key := source.filter (· ∉ destination)

theorem nothing_created (source destination closed open_ : List Key)
    (h : inSync source destination closed open_ = true) : created source destination = [] := by
  simp [inSync] at h
  simpa [created, List.filter_eq_nil_iff] using h.1

/-- Closing a copy takes a title that is both closed at the source and open at
the destination (see entities/closed-issues-converge). -/
theorem nothing_closed (source destination closed open_ : List Key)
    (h : inSync source destination closed open_ = true) (title : Key)
    (atSource : title ∈ closed) : title ∉ open_ := by
  simp [inSync] at h
  exact h.2 title atSource
