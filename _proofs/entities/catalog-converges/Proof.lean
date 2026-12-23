/-!
After a run whose requests succeed, a project is in the CI/CD catalog exactly
when `ci_cd_catalog` is on, and a project already in the requested state is not
edited.

Model: `actual` is the state on the destination, which the discovery reads with
the project. Assumes nothing else edits the catalog state during the run.
-/

def edited (enabled actual : Bool) : Bool := actual != enabled

def after (enabled actual : Bool) : Bool :=
  if edited enabled actual then enabled else actual

theorem catalog_converges (enabled actual : Bool) : after enabled actual = enabled := by
  cases enabled <;> cases actual <;> rfl

theorem in_sync_is_not_edited (state : Bool) : edited state state = false := by
  cases state <;> rfl
