/-!
A project listing that fails on any page is reported, and what was read before
the failure is still processed.

Model: `listed` is what the pages before the failure returned, `failed` whether
one failed. `Report` records an error exactly when it is given one.
-/

structure Run (Item : Type) where
  processed : List Item
  reported : Bool

def fetchAndProcess {Item : Type} (listed : List Item) (failed : Bool) : Run Item :=
  { processed := listed, reported := failed }

theorem failure_is_reported {Item : Type} (listed : List Item) :
    (fetchAndProcess listed true).reported = true := rfl

theorem listed_is_processed {Item : Type} (listed : List Item) (failed : Bool) :
    (fetchAndProcess listed failed).processed = listed := rfl
