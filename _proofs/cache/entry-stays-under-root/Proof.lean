/-!
A cache entry path never leaves the cache root, whatever the repository URL.

Model: `repoURLSegments` keeps the sanitized segments that are not empty;
`filepath.Join` drops "." and empty elements and resolves "..".
-/

abbrev Segment := List Char

def safe (c : Char) : Bool :=
  ('a' ≤ c && c ≤ 'z') || ('A' ≤ c && c ≤ 'Z') || ('0' ≤ c && c ≤ '9') ||
  c == '.' || c == '_' || c == '-'

def sanitize (s : Segment) : Segment :=
  let out := s.map fun c => if safe c then c else '_'
  if out = ['.'] ∨ out = ['.', '.'] then [] else out

def segments (raw : List Segment) : List Segment := (raw.map sanitize).filter (· ≠ [])

def Proper (s : Segment) : Prop := s ≠ [] ∧ s ≠ ['.'] ∧ s ≠ ['.', '.'] ∧ '/' ∉ s

def join (stack : List Segment) (s : Segment) : List Segment :=
  if s = [] ∨ s = ['.'] then stack else if s = ['.', '.'] then stack.dropLast else stack ++ [s]

theorem segments_proper (raw : List Segment) : ∀ s ∈ segments raw, Proper s := by
  intro s hs
  simp only [segments, List.mem_filter, List.mem_map] at hs
  obtain ⟨⟨x, _, rfl⟩, hne⟩ := hs
  have hne : sanitize x ≠ [] := by simpa using hne
  unfold sanitize at hne ⊢
  dsimp only at hne ⊢
  split at hne
  · exact absurd rfl hne
  · rename_i h
    rw [ite_eq_right h]
    refine ⟨hne, fun c => h (Or.inl c), fun c => h (Or.inr c), fun c => ?_⟩
    obtain ⟨d, _, hd⟩ := List.mem_map.mp c
    split at hd
    · subst hd; rename_i hs; revert hs; decide
    · revert hd; decide

theorem join_proper : ∀ (segs root : List Segment), (∀ s ∈ segs, Proper s) →
    segs.foldl join root = root ++ segs := by
  intro segs
  induction segs with
  | nil => simp
  | cons s rest ih =>
    intro root h
    have hs := h s List.mem_cons_self
    have : join root s = root ++ [s] := by simp [join, hs.1, hs.2.1, hs.2.2.1]
    rw [List.foldl_cons, this, ih _ fun x hx => h x (List.mem_cons_of_mem _ hx)]
    simp

/- `repoPath` puts ".git" on the last segment, after trimming one it already had. -/
theorem suffixed_proper (s : Segment) (h : '/' ∉ s) : Proper (s ++ ['.', 'g', 'i', 't']) := by
  have long : ∀ t : Segment, t.length < 4 → s ++ ['.', 'g', 'i', 't'] ≠ t := by
    intro t ht c
    have := congrArg List.length c
    simp at this; omega
  refine ⟨long _ (by decide), long _ (by decide), long _ (by decide), fun c => ?_⟩
  rcases List.mem_append.mp c with c | c
  · exact h c
  · revert c; decide

theorem entry_under_root (root init : List Segment) (stem : Segment)
    (hinit : ∀ s ∈ init, Proper s) (hstem : '/' ∉ stem) :
    root <+: (init ++ [stem ++ ['.', 'g', 'i', 't']]).foldl join root := by
  rw [join_proper]
  · exact List.prefix_append _ _
  · intro s hs
    rcases List.mem_append.mp hs with hs | hs
    · exact hinit s hs
    · simp at hs; subst hs; exact suffixed_proper stem hstem
