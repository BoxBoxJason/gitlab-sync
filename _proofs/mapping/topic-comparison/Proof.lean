/-!
`StringArraysMatchValues` is set equality on lists without duplicates, which
GitLab topics are.
-/

variable {α : Type} [DecidableEq α]

def matches' (a b : List α) : Prop := a.length = b.length ∧ ∀ x ∈ b, x ∈ a

theorem nodup_length_le : ∀ (b a : List α), b.Nodup → (∀ x ∈ b, x ∈ a) → b.length ≤ a.length := by
  intro b
  induction b with
  | nil => simp
  | cons y ys ih =>
    intro a hn hs
    have ⟨hy, hys⟩ := List.nodup_cons.mp hn
    have hya : y ∈ a := hs y List.mem_cons_self
    have := ih (a.erase y) hys fun x hx => by
      have hne : x ≠ y := fun c => hy (c ▸ hx)
      exact (List.mem_erase_of_ne hne).mpr (hs x (List.mem_cons_of_mem _ hx))
    rw [List.length_erase_of_mem hya] at this
    have : 0 < a.length := List.length_pos_of_mem hya
    simp only [List.length_cons]; omega

theorem matches_iff_same_set (a b : List α) (ha : a.Nodup) (hb : b.Nodup) :
    matches' a b ↔ ∀ x, x ∈ a ↔ x ∈ b := by
  constructor
  · intro ⟨hl, hs⟩ x
    refine ⟨fun hx => ?_, hs x⟩
    refine Classical.byContradiction fun hxb => ?_
    have := nodup_length_le b (a.erase x) hb fun y hy => by
      have hne : y ≠ x := fun c => hxb (c ▸ hy)
      exact (List.mem_erase_of_ne hne).mpr (hs y hy)
    rw [List.length_erase_of_mem hx] at this
    have : 0 < a.length := List.length_pos_of_mem hx
    omega
  · intro h
    refine ⟨?_, fun x hx => (h x).mpr hx⟩
    have h₁ := nodup_length_le a b ha fun x hx => (h x).mp hx
    have h₂ := nodup_length_le b a hb fun x hx => (h x).mpr hx
    omega
