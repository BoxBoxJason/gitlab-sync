/-!
The files planned for the links of a release have distinct names.

Model: names are lists of characters. `claim` prefixes a name, non-empty prefix,
until it is not taken; `claimAll` is the loop of `planReleaseAssets`.
-/

abbrev Name := List Char

def longer (used : List Name) (name : Name) : Nat :=
  (used.filter fun u => name.length ≤ u.length).length

/-- Prefixing a taken name leaves fewer taken names at least as long. -/
theorem prefixing_progresses (used : List Name) (p : Char) (pre name : Name)
    (taken : name ∈ used) : longer used (p :: pre ++ name) < longer used name := by
  have mono : ∀ l : List Name,
      (l.filter fun u => (p :: pre ++ name).length ≤ u.length).length
        ≤ (l.filter fun u => name.length ≤ u.length).length := by
    intro l
    induction l with
    | nil => simp
    | cons u l ih =>
      simp only [List.filter_cons, decide_eq_true_eq, List.length_append, List.length_cons] at ih ⊢
      split <;> split <;> (try simp only [List.length_cons]) <;> omega
  unfold longer
  induction used with
  | nil => simp at taken
  | cons u used ih =>
    simp only [List.filter_cons, decide_eq_true_eq]
    by_cases e : u = name
    · subst e
      have := mono used
      have tooShort : ¬ (p :: pre ++ u).length ≤ u.length := by simp; omega
      simp only [tooShort, ite_false, Nat.le_refl, ite_true, List.length_cons]
      omega
    · have rest : name ∈ used := by
        cases taken with
        | head => exact absurd rfl e
        | tail _ h => exact h
      have := ih rest
      split <;> split <;> simp_all <;> omega

def claim (p : Char) (pre : Name) (used : List Name) (name : Name) : Name :=
  if _h : name ∈ used then claim p pre used (p :: pre ++ name) else name
termination_by longer used name
decreasing_by exact prefixing_progresses used p pre name _h

theorem claim_is_free (p : Char) (pre : Name) (used : List Name) (name : Name) :
    claim p pre used name ∉ used := by
  fun_induction claim p pre used name with
  | case1 _ _ ih => exact ih
  | case2 name free => exact free

/-- Each link brings its base name and the prefix made of its ID. -/
def claimAll (used : List Name) : List (Char × Name × Name) → List Name
  | [] => used
  | (p, pre, base) :: links => claimAll (claim p pre used base :: used) links

theorem file_names_are_unique (links : List (Char × Name × Name)) :
    ∀ used : List Name, used.Nodup → (claimAll used links).Nodup := by
  induction links with
  | nil => intro used h; exact h
  | cons link links ih =>
    intro used h
    exact ih _ (List.nodup_cons.mpr ⟨claim_is_free _ _ _ _, h⟩)
