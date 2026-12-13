/-!
A push, and the deletions it carries, only happens when the local copy of the
source holds a branch or a tag.

Model: refs are classified by namespace. `push` is `pushMirror`: it returns the
destination it leaves, or `none` when it refuses.
-/

inductive Namespace where
  | heads
  | tags
  | hidden
  | other

def branchOrTag : Namespace → Bool
  | .heads => true
  | .tags => true
  | _ => false

variable {Destination : Type}

def push (held : List Namespace) (mirrored : Destination) : Option Destination :=
  if held.any branchOrTag then some mirrored else none

theorem emptied_source_is_never_mirrored (held : List Namespace) (mirrored : Destination)
    (emptied : ∀ n ∈ held, branchOrTag n = false) : push held mirrored = none := by
  have : held.any branchOrTag = false := by
    simpa [List.any_eq_false] using emptied
  simp [push, this]
