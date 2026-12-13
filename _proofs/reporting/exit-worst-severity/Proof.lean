/-!
Whatever the interleaving of concurrent `Report` calls, once they have all
returned the tally is the highest severity reported. Holds for any number of
goroutines.
-/

inductive Pc where
  | idle
  | loaded (current : Nat)
  | done

structure State (n : Nat) where
  tally : Nat
  pc : Fin n → Pc

def update {n} (f : Fin n → Pc) (i : Fin n) (v : Pc) : Fin n → Pc := fun j => if j = i then v else f j

/-- One atomic operation of the loop in `Report`, by goroutine `i`. -/
inductive Step {n} (sev : Fin n → Nat) : State n → State n → Prop where
  | load (s : State n) (i) (h : s.pc i = .idle) :
      Step sev s ⟨s.tally, update s.pc i (.loaded s.tally)⟩
  | skip (s : State n) (i c) (h : s.pc i = .loaded c) (le : sev i ≤ c) :
      Step sev s ⟨s.tally, update s.pc i .done⟩
  | swap (s : State n) (i c) (h : s.pc i = .loaded c) (gt : c < sev i) (eq : s.tally = c) :
      Step sev s ⟨sev i, update s.pc i .done⟩
  | retry (s : State n) (i c) (h : s.pc i = .loaded c) (gt : c < sev i) (ne : s.tally ≠ c) :
      Step sev s ⟨s.tally, update s.pc i .idle⟩

inductive Reachable {n} (sev : Fin n → Nat) : State n → Prop where
  | init : Reachable sev ⟨0, fun _ => .idle⟩
  | step {s t} : Reachable sev s → Step sev s t → Reachable sev t

def Invariant {n} (sev : Fin n → Nat) (s : State n) : Prop :=
  (∀ i, s.pc i = .done → sev i ≤ s.tally) ∧
  (∀ i c, s.pc i = .loaded c → c ≤ s.tally) ∧
  (s.tally = 0 ∨ ∃ i, sev i = s.tally)

theorem inv_reachable {n} (sev : Fin n → Nat) (s : State n) (h : Reachable sev s) : Invariant sev s := by
  induction h with
  | init => exact ⟨by simp, by simp, Or.inl rfl⟩
  | step _ st ih =>
    obtain ⟨hd, hl, hw⟩ := ih
    cases st with
    | load i h =>
      refine ⟨fun j hj => ?_, fun j c hj => ?_, hw⟩
      · simp only [update] at hj; split at hj
        · cases hj
        · exact hd j hj
      · simp only [update] at hj; split at hj
        · cases hj; exact Nat.le_refl _
        · exact hl j c hj
    | skip i c h le =>
      refine ⟨fun j hj => ?_, fun j c' hj => ?_, hw⟩
      · simp only [update] at hj; split at hj
        · subst j; exact Nat.le_trans le (hl i c h)
        · exact hd j hj
      · simp only [update] at hj; split at hj
        · cases hj
        · exact hl j c' hj
    | swap i c h gt eq =>
      refine ⟨fun j hj => ?_, fun j c' hj => ?_, Or.inr ⟨i, rfl⟩⟩
      · simp only [update] at hj; split at hj
        · subst j; exact Nat.le_refl _
        · have := hd j hj; show sev j ≤ sev i; omega
      · simp only [update] at hj; split at hj
        · cases hj
        · have := hl j c' hj; show c' ≤ sev i; omega
    | retry i c h gt ne =>
      refine ⟨fun j hj => ?_, fun j c' hj => ?_, hw⟩
      · simp only [update] at hj; split at hj
        · cases hj
        · exact hd j hj
      · simp only [update] at hj; split at hj
        · cases hj
        · exact hl j c' hj

theorem tally_is_worst {n} (sev : Fin n → Nat) (s : State n) (h : Reachable sev s)
    (all : ∀ i, s.pc i = .done) :
    (∀ i, sev i ≤ s.tally) ∧ (s.tally = 0 ∨ ∃ i, sev i = s.tally) :=
  have ⟨hd, _, hw⟩ := inv_reachable sev s h
  ⟨fun i => hd i (all i), hw⟩
