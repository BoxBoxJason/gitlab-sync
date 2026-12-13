/-!
Every group filter is under exactly one root of `rootGroupFilters`: discovering
the roots finds each mapped group once.

Model: a path is its list of segments, leaf first; `<:+` is "ancestor of or equal to".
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

def IsRoot (filter : Path → Bool) (r : Path) : Prop :=
  r ≠ [] ∧ filter r = true ∧ closest filter r.tail = none

theorem root_exists : ∀ f : Path, f ≠ [] → filter f = true → ∃ r, IsRoot filter r ∧ r <:+ f := by
  intro f
  induction hn : f.length using Nat.strongRecOn generalizing f with
  | ind n ih =>
    intro hne hf
    cases hc : closest filter f.tail with
    | none => exact ⟨f, ⟨hne, hf, hc⟩, List.suffix_refl _⟩
    | some q =>
      have ⟨hq, hs, hqne⟩ := closest_sound hc
      have hlt : q.length < n := by
        have h1 := hs.length_le
        have h2 : f.length ≠ 0 := by simpa [List.length_eq_zero_iff] using hne
        simp [List.length_tail] at h1
        omega
      have ⟨r, hr, hsub⟩ := ih q.length hlt q rfl hqne hq
      exact ⟨r, hr, hsub.trans (hs.trans (List.tail_suffix f))⟩

theorem root_unique {f r₁ r₂ : Path} (h₁ : IsRoot filter r₁) (h₂ : IsRoot filter r₂)
    (s₁ : r₁ <:+ f) (s₂ : r₂ <:+ f) : r₁ = r₂ := by
  have key : ∀ {a b : Path}, IsRoot filter a → IsRoot filter b → a <:+ b → a = b := by
    intro a b ha hb hab
    cases b with
    | nil => exact absurd rfl hb.1
    | cons x xs =>
      rcases List.suffix_cons_iff.mp hab with heq | hsub
      · exact heq
      · have := closest_none.mp hb.2.2 a hsub ha.1
        rw [ha.2.1] at this; cases this
  rcases List.suffix_or_suffix_of_suffix s₁ s₂ with h | h
  · exact key h₁ h₂ h
  · exact (key h₂ h₁ h).symm
