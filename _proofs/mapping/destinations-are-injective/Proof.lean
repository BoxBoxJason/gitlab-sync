/-!
After `DropCollidingDestinations`, no two entries share a destination path, and
no configured entry is lost to a discovered one.

Model: `destination` is the case-folded path. `keep` is the loop over the sorted
claims, `taken` the keys of `owners`.
-/

structure Claim where
  source : Nat
  destination : Nat

def keep (taken : List Nat) : List Claim → List Claim
  | [] => []
  | c :: rest =>
    if c.destination ∈ taken then keep taken rest
    else c :: keep (c.destination :: taken) rest

theorem kept_are_free_and_distinct (claims : List Claim) :
    ∀ taken, ((keep taken claims).map (·.destination)).Nodup ∧
      ∀ c ∈ keep taken claims, c.destination ∉ taken := by
  induction claims with
  | nil => simp [keep]
  | cons claim rest ih =>
    intro taken
    unfold keep
    split
    · exact ih taken
    · rename_i free
      have h := ih (claim.destination :: taken)
      constructor
      · rw [List.map_cons, List.nodup_cons]
        refine ⟨?_, h.1⟩
        intro mem
        obtain ⟨c, hc, same⟩ := List.mem_map.mp mem
        exact h.2 c hc (same ▸ List.mem_cons_self)
      · intro c hc
        cases List.mem_cons.mp hc with
        | inl e => exact e ▸ free
        | inr hr => exact fun t => h.2 c hr (List.mem_cons_of_mem _ t)

theorem destinations_are_injective (claims : List Claim) :
    ((keep [] claims).map (·.destination)).Nodup :=
  (kept_are_free_and_distinct claims []).1

/-- The configured claims sort first and, the mapping being validated, have
distinct destinations: all of them are kept. -/
theorem configured_are_kept (discovered : List Claim) (configured : List Claim) :
    ∀ taken, (configured.map (·.destination)).Nodup → (∀ c ∈ configured, c.destination ∉ taken) →
      ∀ c ∈ configured, c ∈ keep taken (configured ++ discovered) := by
  induction configured with
  | nil => simp
  | cons claim rest ih =>
    intro taken distinct free c hc
    rw [List.map_cons, List.nodup_cons] at distinct
    have here := free claim List.mem_cons_self
    rw [List.cons_append, keep, ite_eq_right here]
    cases List.mem_cons.mp hc with
    | inl e => exact e ▸ List.mem_cons_self
    | inr hr =>
      refine List.mem_cons_of_mem _ (ih _ distinct.2 ?_ c hr)
      intro d hd t
      cases List.mem_cons.mp t with
      | inl same => exact distinct.1 (same ▸ List.mem_map_of_mem hd)
      | inr old => exact free d (List.mem_cons_of_mem _ hd) old
