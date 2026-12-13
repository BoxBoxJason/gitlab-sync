/-!
Without the `visibility` option a destination is never more visible than its
source; with it, it has exactly the visibility asked for.

Model: visibilities are ordered private < internal < public. `source` is `none`
when the source does not tell its visibility.
-/

inductive Visibility where
  | priv
  | internal
  | pub

def rank : Visibility → Nat
  | .priv => 0
  | .internal => 1
  | .pub => 2

def visibilityFor (option source : Option Visibility) : Visibility :=
  match option with
  | some v => v
  | none => source.getD .priv

theorem never_exceeds_source (source : Visibility) :
    rank (visibilityFor none (some source)) ≤ rank source := Nat.le_refl _

theorem unknown_source_is_private : visibilityFor none none = .priv := rfl

theorem option_is_applied (v : Visibility) (source : Option Visibility) :
    visibilityFor (some v) source = v := rfl
