/-!
Dropping the source project from the key of a copy loses nothing: two copied
links with the same key name the same source file.

Model: `plan` copies a package link only when it belongs to the mirrored project
(`pathInProject`, see credentials/download-stays-in-project). A project has one
identity here, its ID and path being two spellings of it.
-/

structure File where
  project : Nat
  name : Nat
  version : Nat
  fileName : Nat

def plan (source : Nat) (link : File) : Option File :=
  if link.project = source then some link else none

def key (file : File) : Nat × Nat × Nat := (file.name, file.version, file.fileName)

theorem projects_stay_distinct (source : Nat) (a b x y : File)
    (planA : plan source a = some x) (planB : plan source b = some y)
    (same : key x = key y) : x = y := by
  unfold plan at planA planB
  split at planA <;> split at planB <;> simp at planA planB
  subst planA planB
  cases a; cases b; simp_all [key]
