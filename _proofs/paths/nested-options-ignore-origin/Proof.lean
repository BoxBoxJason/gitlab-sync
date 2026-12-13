/-!
Options read from the closest entry of the mapping are those of the closest
configured group, whatever entries the fetch has added and in whatever order.

Model: a path is its segments, deepest first. `lookup` returns the options a
path gets from the closest entry at or above it. `configured` is the mapping as
loaded; `table` is the mapping during the run.
-/

abbrev Path := List String

structure Options where
  flags : Nat
  destination : Path

abbrev Table := Path → Option Options

def child (name : String) (o : Options) : Options :=
  { o with destination := name :: o.destination }

def lookup (t : Table) : Path → Option Options
  | [] => t []
  | name :: parent =>
    match t (name :: parent) with
    | some o => some o
    | none => (lookup t parent).map (child name)

/-- The table holds the configured entries, and every other entry is what the
configuration gives that path. -/
structure Sound (configured table : Table) : Prop where
  keeps : ∀ p o, configured p = some o → table p = some o
  derived : ∀ p o, table p = some o → lookup configured p = some o

theorem lookup_ignores_additions (configured table : Table) (h : Sound configured table) :
    ∀ p, lookup table p = lookup configured p := by
  have missing : ∀ p, table p = none → configured p = none := by
    intro p none_
    cases c : configured p with
    | none => rfl
    | some o => rw [h.keeps p o c] at none_; cases none_
  intro p
  induction p with
  | nil =>
    cases e : table [] with
    | none => simp [lookup, e, missing [] e]
    | some o =>
      have := h.derived [] o e
      simp only [lookup] at this ⊢
      rw [e, this]
  | cons name parent ih =>
    cases e : table (name :: parent) with
    | none =>
      have c := missing _ e
      simp [lookup, e, c, ih]
    | some o =>
      rw [h.derived _ o e]
      simp [lookup, e]

/-- Storing what `lookup` returns keeps the table sound, so the result above
holds after any sequence of stores. -/
theorem store_keeps_sound (configured table : Table) (h : Sound configured table)
    (p : Path) (o : Options) (found : lookup table p = some o) (new : table p = none) :
    Sound configured (fun q => if q = p then some o else table q) := by
  constructor
  · intro q v c
    by_cases e : q = p
    · rw [e] at c
      rw [h.keeps p v c] at new
      cases new
    · simp [e, h.keeps q v c]
  · intro q v stored
    by_cases e : q = p
    · simp [e] at stored
      rw [e, ← lookup_ignores_additions configured table h, found, stored]
    · simp [e] at stored
      exact h.derived q v stored
