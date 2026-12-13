/-!
`deleteLinkedPackageFile` never deletes a package file a source link is copied to.

Model: the function yields the files to delete for one destination link: none
when the link is not a file of the project (`own` fails) or the file is referenced.
-/

variable {Link File : Type} [DecidableEq File]

def toDelete (own : Link → Option File) (referenced : List File) (link : Link) : Option File :=
  match own link with
  | some f => if f ∈ referenced then none else some f
  | none => none

theorem referenced_survives (own : Link → Option File) (referenced : List File) (link : Link)
    (f : File) (h : toDelete own referenced link = some f) : f ∉ referenced := by
  unfold toDelete at h
  split at h
  · split at h
    · cases h
    · cases h; assumption
  · cases h
