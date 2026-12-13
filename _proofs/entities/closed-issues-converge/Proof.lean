/-!
A run closes every open copy of a closed issue, so a close that failed is
retried until it succeeds, and it closes no copy of an open issue.

Model: `key` is the title and description of an issue. `closeThem` is closing
what `issuesToClose` returns, with every request succeeding.
-/

structure Issue where
  key : Nat
  closed : Bool

/-- Every source issue with this key is closed, and there is one. -/
def allClosed (source : List Issue) (key : Nat) : Bool :=
  source.any (·.key == key) && source.all fun i => i.key != key || i.closed

def toClose (source : List Issue) (copy : Issue) : Bool :=
  !copy.closed && allClosed source copy.key

def closeThem (source destination : List Issue) : List Issue :=
  destination.map fun c => if toClose source c then { c with closed := true } else c

theorem copies_converge (source destination : List Issue) (copy : Issue)
    (present : copy ∈ closeThem source destination)
    (done : allClosed source copy.key = true) : copy.closed = true := by
  obtain ⟨before, _, rfl⟩ := List.mem_map.mp present
  cases h : before.closed <;> simp_all [toClose] <;> split at done <;> simp_all

theorem open_issues_keep_their_copies (source : List Issue) (issue copy : Issue)
    (inSource : issue ∈ source) (isOpen : issue.closed = false) (same : issue.key = copy.key) :
    toClose source copy = false := by
  have : allClosed source copy.key = false := by
    simp only [allClosed, Bool.and_eq_false_iff, List.all_eq_false]
    exact Or.inr ⟨issue, inSource, by simp [same, isOpen]⟩
  simp [toClose, this]
