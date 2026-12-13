/-!
`ensureGroup` creates a missing group with the visibility of its closest
existing ancestor, so never more visible than it.

Model: a path is its list of segments, leaf first. Assumes existing groups
report a visibility.
-/

abbrev Path := List String

/-- Visibility of the group at a path once `ensureGroup` returned it. -/
def ensured (existing : Path → Option Nat) (fallback : Nat) : Path → Nat
  | [] => fallback
  | s :: parent =>
    match existing (s :: parent) with
    | some v => v
    | none => ensured existing fallback parent

def closestExisting (existing : Path → Option Nat) : Path → Option Nat
  | [] => none
  | s :: parent =>
    match existing (s :: parent) with
    | some v => some v
    | none => closestExisting existing parent

theorem inherits_closest_ancestor (existing : Path → Option Nat) (fallback v : Nat) :
    ∀ p, closestExisting existing p = some v → ensured existing fallback p = v := by
  intro p
  induction p with
  | nil => simp [closestExisting]
  | cons s parent ih =>
    unfold closestExisting ensured
    split
    · simp
    · exact ih

theorem top_level_uses_fallback (existing : Path → Option Nat) (fallback : Nat) :
    ∀ p, closestExisting existing p = none → ensured existing fallback p = fallback := by
  intro p
  induction p with
  | nil => intro _; rfl
  | cons s parent ih =>
    unfold closestExisting ensured
    split
    · simp
    · exact ih
