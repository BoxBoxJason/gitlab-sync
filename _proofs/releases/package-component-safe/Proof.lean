/-!
`sanitizePackageComponent` only outputs allowed characters, never "..", never a
leading or trailing ".", and is idempotent.

Model: `strings.ReplaceAll(s, "..", ".")` repeated until no ".." is left is
`collapse`, which keeps one dot of every run of dots.
-/

def allowed (c : Char) : Bool :=
  ('a' ≤ c && c ≤ 'z') || ('A' ≤ c && c ≤ 'Z') || ('0' ≤ c && c ≤ '9') ||
  c == '.' || c == '_' || c == '-' || c == '+' || c == '~'

def clean (c : Char) : Char := if allowed c then c else '-'

def collapse : List Char → List Char
  | [] => []
  | c :: rest =>
    match collapse rest with
    | d :: tl => if c = '.' ∧ d = '.' then d :: tl else c :: d :: tl
    | [] => [c]

def dropDots (l : List Char) : List Char := l.dropWhile (· == '.')

def trim (l : List Char) : List Char := (dropDots (dropDots l).reverse).reverse

def sanitize (l : List Char) : List Char := trim (collapse (l.map clean))

def NoDotDot (l : List Char) : Prop := ¬ ['.', '.'] <:+: l

theorem clean_allowed (c : Char) : allowed (clean c) = true := by
  unfold clean; split
  · assumption
  · decide

theorem collapse_subset : ∀ l, ∀ x ∈ collapse l, x ∈ l := by
  intro l
  induction l with
  | nil => simp [collapse]
  | cons c rest ih =>
    intro x hx
    unfold collapse at hx
    split at hx
    · rename_i d tl h
      rw [h] at ih
      split at hx
      · exact List.mem_cons_of_mem _ (ih x hx)
      · rcases List.mem_cons.mp hx with rfl | h'
        · exact List.mem_cons_self
        · exact List.mem_cons_of_mem _ (ih x h')
    · simp at hx; simp [hx]

theorem noDotDot_cons {c d : Char} {tl : List Char} :
    NoDotDot (c :: d :: tl) ↔ ¬ (c = '.' ∧ d = '.') ∧ NoDotDot (d :: tl) := by
  unfold NoDotDot
  rw [List.infix_cons_iff]
  simp [List.cons_prefix_cons, not_or, eq_comm]

theorem noDotDot_single (c : Char) : NoDotDot [c] := by
  intro h; simpa using h.length_le

theorem collapse_noDotDot : ∀ l, NoDotDot (collapse l) := by
  intro l
  induction l with
  | nil => intro h; simpa [collapse] using h.length_le
  | cons c rest ih =>
    unfold collapse
    split
    · rename_i d tl h
      rw [h] at ih
      split
      · exact ih
      · exact noDotDot_cons.mpr ⟨‹_›, ih⟩
    · exact noDotDot_single c

theorem collapse_id : ∀ l, NoDotDot l → collapse l = l := by
  intro l
  induction l with
  | nil => simp [collapse]
  | cons c rest ih =>
    intro h
    cases rest with
    | nil => simp [collapse]
    | cons d tl =>
      have ⟨hcd, htl⟩ := noDotDot_cons.mp h
      unfold collapse
      rw [ih htl]
      simp [hcd]

theorem trim_infix (l : List Char) : trim l <:+: l := by
  have h₁ : dropDots l <:+ l := List.dropWhile_suffix _
  have h₂ : dropDots (dropDots l).reverse <:+ (dropDots l).reverse := List.dropWhile_suffix _
  have h₃ : trim l <+: dropDots l := by
    have := List.reverse_prefix.mpr h₂
    simpa [trim] using this
  exact h₃.isInfix.trans h₁.isInfix

theorem head_dropDots (l : List Char) : (dropDots l).head? ≠ some '.' := by
  induction l with
  | nil => simp [dropDots]
  | cons c rest ih =>
    by_cases h : c = '.'
    · simpa [dropDots, h] using ih
    · simp [dropDots, h]

theorem trim_head (l : List Char) : (trim l).head? ≠ some '.' := by
  intro h
  have hp : trim l <+: dropDots l := by
    have := List.reverse_prefix.mpr (List.dropWhile_suffix (l := (dropDots l).reverse) (· == '.'))
    simpa [trim, dropDots] using this
  obtain ⟨t, ht⟩ := hp
  apply head_dropDots l
  rw [← ht, List.head?_append, h]
  rfl

theorem trim_last (l : List Char) : (trim l).getLast? ≠ some '.' := by
  unfold trim
  rw [List.getLast?_reverse]
  exact head_dropDots _

theorem dropDots_id (l : List Char) (h : l.head? ≠ some '.') : dropDots l = l := by
  cases l with
  | nil => rfl
  | cons c rest =>
    have : c ≠ '.' := by simpa using h
    simp [dropDots, this]

theorem sanitize_allowed (l : List Char) : ∀ x ∈ sanitize l, allowed x = true := by
  intro x hx
  have h₁ := (trim_infix _).subset hx
  have h₂ := collapse_subset _ x h₁
  obtain ⟨c, _, rfl⟩ := List.mem_map.mp h₂
  exact clean_allowed c

theorem sanitize_noDotDot (l : List Char) : NoDotDot (sanitize l) :=
  fun h => collapse_noDotDot (l.map clean) (h.trans (trim_infix _))

theorem sanitize_ends (l : List Char) :
    (sanitize l).head? ≠ some '.' ∧ (sanitize l).getLast? ≠ some '.' :=
  ⟨trim_head _, trim_last _⟩

theorem sanitize_idempotent (l : List Char) : sanitize (sanitize l) = sanitize l := by
  have hmap : (sanitize l).map clean = sanitize l := by
    conv => rhs; rw [← List.map_id (sanitize l)]
    apply List.map_congr_left
    intro x hx
    simp [clean, sanitize_allowed l x hx]
  have htrim : trim (sanitize l) = sanitize l := by
    have ⟨h₁, h₂⟩ := sanitize_ends l
    unfold trim
    rw [dropDots_id _ h₁, dropDots_id _ (by rwa [List.head?_reverse]), List.reverse_reverse]
  show trim (collapse ((sanitize l).map clean)) = sanitize l
  rw [hmap, collapse_id _ (sanitize_noDotDot l), htrim]
