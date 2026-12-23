/-!
After a run whose requests succeed, a project is in the CI/CD catalog exactly
when `ci_cd_catalog` is on, and a project already in the requested state is not
edited.

Model: `actual` is the state on the destination. `found` is what the project
found carries: `actual` through GraphQL (`complete`), or false through the REST
listings, which leave the field out. `read` is getting the project, `none` when
it fails. The REST API of an instance older than the field never reports a project
as being in the catalog, its GraphQL API does. Assumes nothing else edits the catalog state during the run.
-/

def state (complete found : Bool) (read : Option Bool) : Option Bool :=
  if found || complete then some found else read

def edited (enabled : Bool) (known : Option Bool) : Bool := known != some enabled

def after (enabled actual : Bool) (known : Option Bool) : Bool :=
  if edited enabled known then enabled else actual

/-- What the destination told about the project is true. -/
structure Faithful (actual complete found : Bool) (read : Option Bool) : Prop where
  discovered : complete = true → found = actual
  listed : found = true → actual = true
  got : ∀ value, read = some value → value = actual

theorem known_state_is_actual {actual complete found : Bool} {read : Option Bool}
    (h : Faithful actual complete found read) (value : Bool)
    (known : state complete found read = some value) : value = actual := by
  obtain ⟨discovered, listed, got⟩ := h
  unfold state at known
  split at known
  · rename_i told
    cases found with
    | true => exact (Option.some.inj known).symm.trans (listed rfl).symm
    | false => exact (Option.some.inj known).symm.trans (discovered (by simpa using told))
  · exact got value known

theorem catalog_converges {actual complete found : Bool} {read : Option Bool}
    (h : Faithful actual complete found read) (enabled : Bool) :
    after enabled actual (state complete found read) = enabled := by
  unfold after edited
  split
  · rfl
  · rename_i same
    exact (known_state_is_actual h enabled (by simpa using same)).symm

theorem in_sync_is_not_edited {actual complete found : Bool} {read : Option Bool}
    (h : Faithful actual complete found read)
    (known : (state complete found read).isSome = true) :
    edited actual (state complete found read) = false := by
  obtain ⟨value, isValue⟩ := Option.isSome_iff_exists.mp known
  simp [edited, isValue, known_state_is_actual h value isValue]

/-- Without the option, an instance older than the field is not sent it for a
project not reported as being in the catalog, unless getting the project failed. -/
theorem older_instance_is_not_edited (complete : Bool) :
    edited false (state complete false (some false)) = false := by
  cases complete <;> rfl
