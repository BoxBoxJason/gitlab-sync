/-!
The mirroring push:
  * leaves the destination in sync, as `refsInSync` defines it (`push_converges`);
  * changes nothing when `refsInSync` holds, so skipping it is safe (`synced_push_is_noop`);
  * only deletes branches and tags the source lacks, never the default branch (`push_spares`);
  * carries every pushable source ref despite the narrowed fetch (`fetch_covers_push`).

Model: a repository maps ref names to hashes. Assumes the push applies every
update (no directory/file ref conflict, no server refusal), the source holds a
pushable ref, branches and tags are pushable, and stale refs are pruned.
-/

variable {Name Hash : Type} [DecidableEq Name]

abbrev Repo (Name Hash : Type) := Name → Option Hash

structure Rules (Name : Type) where
  pushable : Name → Bool
  branchOrTag : Name → Bool
  head : Option Name
  branch_pushable : ∀ n, branchOrTag n = true → pushable n = true

/- What `fetchRefSpecs` and `dropUnfetchedRefs` leave in the local copy. -/
def fetched (r : Rules Name) (source : Repo Name Hash) : Repo Name Hash :=
  fun n => if r.pushable n then source n else none

def push (r : Rules Name) (source dest : Repo Name Hash) : Repo Name Hash := fun n =>
  match fetched r source n with
  | some h => some h
  | none => if r.branchOrTag n = true ∧ r.head ≠ some n then none else dest n

def InSync (r : Rules Name) (source dest : Repo Name Hash) : Prop :=
  (∀ n h, r.pushable n = true → source n = some h → dest n = some h) ∧
  (∀ n, r.branchOrTag n = true → (dest n).isSome → r.head ≠ some n → (source n).isSome)

variable (r : Rules Name) (source dest : Repo Name Hash)

omit [DecidableEq Name] in
theorem fetch_covers_push (n : Name) (h : r.pushable n = true) :
    fetched r source n = source n := by simp [fetched, h]

theorem push_converges : InSync r source (push r source dest) := by
  constructor
  · intro n h hp hs
    simp [push, fetched, hp, hs]
  · intro n hb hsome hhead
    have hp := r.branch_pushable n hb
    cases hs : source n with
    | some _ => rfl
    | none => simp [push, fetched, hp, hs, hb, hhead] at hsome

theorem synced_push_is_noop (h : InSync r source dest) : push r source dest = dest := by
  funext n
  unfold push
  split
  · rename_i x hx
    unfold fetched at hx
    split at hx
    · exact (h.1 n x ‹_› hx).symm
    · cases hx
  · rename_i hx
    split
    · rename_i hc
      have hp := r.branch_pushable n hc.1
      cases hd : dest n with
      | none => rfl
      | some y =>
        have := h.2 n hc.1 (by simp [hd]) hc.2
        simp [fetched, hp] at hx
        simp [hx] at this
    · rfl

theorem push_spares (n : Name) (hd : (dest n).isSome) (hgone : push r source dest n = none) :
    r.branchOrTag n = true ∧ r.head ≠ some n ∧ source n = none := by
  unfold push at hgone
  split at hgone
  · cases hgone
  · rename_i hx
    split at hgone
    · rename_i hc
      refine ⟨hc.1, hc.2, ?_⟩
      simpa [fetched, r.branch_pushable n hc.1] using hx
    · rw [hgone] at hd; cases hd
