/-!
`closestGroupFilter` and `MatchPathAgainstFilters` return the deepest filter that is the path or one of its
ancestors, and nothing when there is none.

Model: a path is its list of segments, leaf first, so `parentPath` is `tail` and
"is an ancestor of or equal to" is the suffix relation `<:+`.
-/

abbrev Path := List String

def closest (filter : Path → Bool) : Path → Option Path
  | [] => none
  | s :: rest => if filter (s :: rest) then some (s :: rest) else closest filter rest

variable {filter : Path → Bool}

theorem closest_sound : ∀ {p q}, closest filter p = some q → filter q = true ∧ q <:+ p ∧ q ≠ [] := by
  intro p
  induction p with
  | nil => simp [closest]
  | cons s rest ih =>
    intro q h
    unfold closest at h
    split at h
    · cases h; exact ⟨‹_›, List.suffix_refl _, by simp⟩
    · have ⟨hf, hs, hn⟩ := ih h
      exact ⟨hf, hs.trans (List.suffix_cons s rest), hn⟩

theorem closest_deepest : ∀ {p q}, closest filter p = some q →
    ∀ r, r <:+ p → r ≠ [] → filter r = true → r <:+ q := by
  intro p
  induction p with
  | nil => simp [closest]
  | cons s rest ih =>
    intro q h r hr hne hf
    unfold closest at h
    split at h
    · cases h; exact hr
    · rcases List.suffix_cons_iff.mp hr with heq | hsub
      · subst heq; contradiction
      · exact ih h r hsub hne hf

theorem closest_none : ∀ {p}, closest filter p = none ↔ ∀ r, r <:+ p → r ≠ [] → filter r = false := by
  intro p
  induction p with
  | nil =>
    refine ⟨fun _ r hr hne => ?_, fun _ => rfl⟩
    exact absurd (List.suffix_nil.mp hr) hne
  | cons s rest ih =>
    unfold closest
    split
    · rename_i h
      refine ⟨fun c => by simp at c, fun hall => ?_⟩
      have := hall (s :: rest) (List.suffix_refl _) (by simp)
      rw [h] at this; cases this
    · rename_i h
      rw [ih]
      constructor
      · intro hall r hr hne
        rcases List.suffix_cons_iff.mp hr with heq | hsub
        · subst heq; simpa using h
        · exact hall r hsub hne
      · intro hall r hr hne
        exact hall r (hr.trans (List.suffix_cons s rest)) hne
