/-!
`refSpecBatches` splits the refspecs without losing, duplicating or reordering
any, emits no empty batch, and only exceeds the limit with a single refspec.

Model: a refspec is its length in bytes, `+1` for the separator included.
-/

def size (b : List Nat) : Nat := b.sum

def batches (limit : Nat) : List Nat → List Nat → List (List Nat)
  | current, [] => if current = [] then [] else [current]
  | current, x :: rest =>
    if current ≠ [] ∧ size current + x > limit then current :: batches limit [x] rest
    else batches limit (current ++ [x]) rest

theorem batches_flatten (limit : Nat) : ∀ input current,
    (batches limit current input).flatten = current ++ input := by
  intro input
  induction input with
  | nil => intro current; unfold batches; split <;> simp [*]
  | cons x rest ih =>
    intro current
    unfold batches
    split <;> simp [ih]

def Fits (limit : Nat) (b : List Nat) : Prop := b ≠ [] ∧ (size b ≤ limit ∨ b.length = 1)

theorem batches_fit (limit : Nat) : ∀ input current, (current = [] ∨ Fits limit current) →
    ∀ b ∈ batches limit current input, Fits limit b := by
  intro input
  induction input with
  | nil =>
    intro current hc b hb
    unfold batches at hb
    split at hb
    · cases hb
    · rename_i hne
      simp at hb; subst hb
      exact hc.resolve_left hne
  | cons x rest ih =>
    intro current hc b hb
    unfold batches at hb
    split at hb
    · rename_i h
      rcases List.mem_cons.mp hb with rfl | hb
      · exact hc.resolve_left h.1
      · exact ih [x] (Or.inr ⟨by simp, Or.inr rfl⟩) b hb
    · rename_i h
      refine ih (current ++ [x]) (Or.inr ⟨by simp, ?_⟩) b hb
      by_cases he : current = []
      · simp [he]
      · left
        have hle : ¬ size current + x > limit := fun c => h ⟨he, c⟩
        simp only [size, List.sum_append, List.sum_cons, List.sum_nil] at hle ⊢
        omega
