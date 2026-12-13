/-!
Distinct tags are stored under distinct package versions.

Model: `sanitize` and `digest` are any functions, `digest` assumed injective (a
truncated SHA-256) and of a fixed length. A version is suffixed when it ends
with the separator and a digest; `marked` recognises that shape.
-/

variable (sanitize : List Char → List Char) (digest : List Char → List Char)
variable (marked : List Char → Bool)

def version (tag : List Char) : List Char :=
  if sanitize tag = tag ∧ marked tag = false then tag
  else sanitize tag ++ '+' :: digest tag

theorem versions_are_distinct
    (injective : ∀ a b, digest a = digest b → a = b)
    (length : ∀ a b, (digest a).length = (digest b).length)
    (recognised : ∀ base tag, marked (base ++ '+' :: digest tag) = true)
    (a b : List Char)
    (same : version sanitize digest marked a = version sanitize digest marked b) : a = b := by
  unfold version at same
  split at same <;> split at same
  · exact same
  · rename_i plain _
    rw [same, recognised] at plain
    exact absurd plain.2 (by simp)
  · rename_i _ plain
    rw [← same, recognised] at plain
    exact absurd plain.2 (by simp)
  · have suffixes := List.append_inj_right' same (by simp [length a b])
    exact injective a b (List.cons.inj suffixes).2
