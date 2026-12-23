/-!
Opening the protection rules of a project before a push:
  * has GitLab accept the forced push of every overwritten branch, when a rule of each could be opened (`push_is_accepted`);
  * only opens rules covering an overwritten branch that GitLab would have refused (`only_refusing_rules_open`);
  * is undone by disallowing force pushes on the opened rules (`restoring_undoes_opening`);
  * leaves no protected branch for the push to delete (`no_protected_deletion_is_pushed`).

Model: a rule is its name, unique in a project. `force` is its "allowed to force push"
setting, the only one changed. GitLab accepts a forced push of a branch when no rule covers
it, or one that covers it allows it (checked on GitLab CE 19.6). `opens` tells whether GitLab
accepts to change a rule. `rules` may be in any order, so in the one they are tried in. The
push rights of the token are not modelled.
-/

variable {Rule Branch : Type} [DecidableEq Rule]

section
variable (rules : List Rule) (covers : Rule → Branch → Bool) (opens : Rule → Bool)

def refused (force : Rule → Bool) (b : Branch) : Bool :=
  rules.any (covers · b) && !rules.any (fun r => covers r b && force r)

structure State (Rule : Type) where
  force : Rule → Bool
  opened : List Rule

/-- One turn of the loop of `openRules`. -/
def openFor (s : State Rule) (b : Branch) : State Rule :=
  if refused rules covers s.force b then
    match rules.find? (fun r => covers r b && opens r) with
    | some r => ⟨fun q => if q = r then true else s.force q, r :: s.opened⟩
    | none => s
  else s

def openAll (force : Rule → Bool) (branches : List Branch) : State Rule :=
  branches.foldl (openFor rules covers opens) ⟨force, []⟩

def restore (s : State Rule) : Rule → Bool :=
  fun r => if r ∈ s.opened then false else s.force r

/-- What holds after any number of turns over branches among `branches`. -/
structure Tracked (force : Rule → Bool) (branches : List Branch) (s : State Rule) : Prop where
  setting : ∀ r, s.force r = (force r || decide (r ∈ s.opened))
  relevant : ∀ r ∈ s.opened, ∃ b ∈ branches, covers r b = true ∧ refused rules covers force b = true

variable {rules covers opens}

omit [DecidableEq Rule] in
theorem refused_iff (force : Rule → Bool) (b : Branch) :
    refused rules covers force b = true ↔
      (∃ r ∈ rules, covers r b = true) ∧ ∀ r ∈ rules, covers r b = true → force r = false := by
  simp [refused]

theorem tracked_step {force : Rule → Bool} {branches : List Branch} {s : State Rule} {b : Branch}
    (h : Tracked rules covers force branches s) (hb : b ∈ branches) :
    Tracked rules covers force branches (openFor rules covers opens s b) := by
  unfold openFor
  split
  · rename_i hr
    split
    · rename_i r found
      have hcov : covers r b = true := by
        have := List.find?_some found
        simp at this
        exact this.1
      constructor
      · intro q
        by_cases hq : q = r
        · simp [hq]
        · simp [hq, h.setting q]
      · intro q hq
        cases List.mem_cons.mp hq with
        | inr old => exact h.relevant q old
        | inl new =>
          subst new
          refine ⟨b, hb, hcov, ?_⟩
          rw [refused_iff] at hr ⊢
          refine ⟨hr.1, fun p hp hc => ?_⟩
          have := hr.2 p hp hc
          rw [h.setting p] at this
          simp at this
          exact this.1
    · exact h
  · exact h

theorem tracked_fold {force : Rule → Bool} {branches : List Branch} (todo : List Branch)
    (sub : ∀ b ∈ todo, b ∈ branches) (s : State Rule) (h : Tracked rules covers force branches s) :
    Tracked rules covers force branches (todo.foldl (openFor rules covers opens) s) := by
  induction todo generalizing s with
  | nil => exact h
  | cons b rest ih =>
    exact ih (fun c hc => sub c (List.mem_cons_of_mem _ hc)) _ (tracked_step h (sub b List.mem_cons_self))

theorem tracked (force : Rule → Bool) (branches : List Branch) :
    Tracked rules covers force branches (openAll rules covers opens force branches) :=
  tracked_fold branches (fun _ h => h) _ ⟨by simp, by simp⟩

theorem only_refusing_rules_open (force : Rule → Bool) (branches : List Branch) (r : Rule)
    (h : r ∈ (openAll rules covers opens force branches).opened) :
    ∃ b ∈ branches, covers r b = true ∧ refused rules covers force b = true :=
  (tracked force branches).relevant r h

theorem restoring_undoes_opening (force : Rule → Bool) (branches : List Branch)
    (r : Rule) (listed : r ∈ rules) :
    restore (openAll rules covers opens force branches) r = force r := by
  have h := tracked (rules := rules) (covers := covers) (opens := opens) force branches
  unfold restore
  split
  · rename_i ho
    obtain ⟨b, _, hc, hr⟩ := h.relevant r ho
    exact (((refused_iff force b).mp hr).2 r listed hc).symm
  · rename_i ho
    simp [h.setting r, ho]

theorem open_keeps_accepted (s : State Rule) (b c : Branch)
    (h : refused rules covers s.force c = false) :
    refused rules covers (openFor rules covers opens s b).force c = false := by
  unfold openFor
  split
  · split
    · rename_i r _
      rw [← Bool.not_eq_true, refused_iff] at h ⊢
      intro ⟨covered, denied⟩
      refine h ⟨covered, fun q hq hc => ?_⟩
      have := denied q hq hc
      by_cases hqr : q = r
      · simp [hqr] at this
      · simpa [hqr] using this
    · exact h
  · exact h

theorem open_accepts (s : State Rule) (b : Branch) (can : ∃ r ∈ rules, covers r b = true ∧ opens r = true) :
    refused rules covers (openFor rules covers opens s b).force b = false := by
  unfold openFor
  split
  · split
    · rename_i r found
      have hcov := List.find?_some found
      have hmem := List.mem_of_find?_eq_some found
      simp at hcov
      rw [← Bool.not_eq_true, refused_iff]
      intro ⟨_, denied⟩
      have := denied r hmem hcov.1
      simp at this
    · rename_i missing
      obtain ⟨r, hr, hc, ho⟩ := can
      have := List.find?_eq_none.mp missing r hr
      simp [hc, ho] at this
  · rename_i h
    simpa using h

theorem push_is_accepted (force : Rule → Bool) (branches : List Branch) (b : Branch) (hb : b ∈ branches)
    (can : refused rules covers force b = false ∨ ∃ r ∈ rules, covers r b = true ∧ opens r = true) :
    refused rules covers (openAll rules covers opens force branches).force b = false := by
  have keep : ∀ (todo : List Branch) (s : State Rule), refused rules covers s.force b = false →
      refused rules covers (todo.foldl (openFor rules covers opens) s).force b = false := by
    intro todo
    induction todo with
    | nil => exact fun _ h => h
    | cons c rest ih => exact fun s h => ih _ (open_keeps_accepted s c b h)
  cases can with
  | inl accepted => exact keep branches _ accepted
  | inr can =>
    obtain ⟨before, after, split⟩ := List.append_of_mem hb
    simp only [openAll, split, List.foldl_append, List.foldl_cons]
    exact keep after _ (open_accepts _ b can)

/- `deleteProtected` deletes the protected ones first, so the push lists the others. -/
omit [DecidableEq Rule] in
theorem no_protected_deletion_is_pushed (deleted : List Branch) (b : Branch)
    (pushed : b ∈ deleted.filter (fun b => !rules.any (covers · b))) :
    ∀ r ∈ rules, covers r b = false := by
  simpa using (List.mem_filter.mp pushed).2

end
