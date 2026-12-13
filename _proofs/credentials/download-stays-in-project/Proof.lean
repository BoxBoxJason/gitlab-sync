/-!
A path `pathInProject` accepts stays below the project it names once the server
resolves "." and "..", so the token never reaches another project.

Model: the path is its unescaped segments, a segment holding "/" being split
first. `accepts` asks for no dot segment and for one of the project prefixes.
-/

abbrev Path := List String

def dot (s : String) : Prop := s = "." ∨ s = ".."

/-- What the server resolves a path to. -/
def resolve : Path → Path → Path
  | stack, [] => stack
  | stack, s :: rest =>
    if s = "." then resolve stack rest
    else if s = ".." then resolve stack.dropLast rest
    else resolve (stack ++ [s]) rest

def accepts (prefixes : List Path) (p : Path) : Prop :=
  (∀ s ∈ p, ¬ dot s) ∧ ∃ pre ∈ prefixes, pre <+: p

theorem resolve_id : ∀ (p stack : Path), (∀ s ∈ p, ¬ dot s) → resolve stack p = stack ++ p := by
  intro p
  induction p with
  | nil => simp [resolve]
  | cons s rest ih =>
    intro stack h
    have hs := h s List.mem_cons_self
    have h1 : s ≠ "." := fun c => hs (Or.inl c)
    have h2 : s ≠ ".." := fun c => hs (Or.inr c)
    unfold resolve
    rw [ite_eq_right h1, ite_eq_right h2, ih _ fun x hx => h x (List.mem_cons_of_mem _ hx)]
    simp

theorem stays_in_project (prefixes : List Path) (p : Path) (h : accepts prefixes p) :
    ∃ pre ∈ prefixes, pre <+: resolve [] p := by
  rw [resolve_id p [] h.1]
  simpa using h.2
