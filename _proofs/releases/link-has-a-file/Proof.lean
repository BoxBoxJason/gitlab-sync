/-!
A link is only created or updated towards a destination copy that exists.

Model: `present` is whether the destination holds a copy, `matches_` whether it
matches the source, `download` how copying ends, `listed` whether the source
package lists the file. `sync` is `syncGenericPackageFile` and `mirror` the
decision of `mirrorGenericPackageAsset`; API calls succeed or abort the run.
-/

inductive Download where
  | ok
  | missing
  | failed

structure Result where
  present : Bool
  copied : Bool

def sync (present matches_ listed : Bool) (download : Download) : Result :=
  if matches_ && present then { present := true, copied := true }
  else match download with
    | .ok => { present := true, copied := true }
    | .missing => if listed then { present, copied := false }
                  else { present := false, copied := false }
    | .failed => { present, copied := false }

/-- Whether a link is created or updated. -/
def mirror (result : Result) : Bool := result.copied

theorem link_has_a_file (present matches_ listed : Bool) (download : Download)
    (linked : mirror (sync present matches_ listed download) = true) :
    (sync present matches_ listed download).present = true := by
  unfold mirror sync at *
  cases present <;> cases matches_ <;> cases listed <;> cases download <;> simp at linked ⊢
