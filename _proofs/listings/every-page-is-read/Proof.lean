/-!
Following `NextPage` until it is absent reads every page of a listing.

Model: the server holds a list of pages and answers page `i` with its items and
the next page number, absent on the last one. No total is used, GitLab omitting
it above 10,000 results. The listing is assumed not to change while it is read.
-/

variable {Item : Type}

def next (pages : List (List Item)) (i : Nat) : Option Nat :=
  if i + 1 < pages.length then some (i + 1) else none

/-- The loop: append the page, stop when there is no next one. -/
def readFrom (pages : List (List Item)) (i : Nat) (read : List Item) : List Item :=
  let read := read ++ pages.getD i []
  if i + 1 < pages.length then readFrom pages (i + 1) read else read
termination_by pages.length - i

theorem reads_the_rest (pages : List (List Item)) (i : Nat) (read : List Item) :
    readFrom pages i read = read ++ (pages.drop i).flatten := by
  fun_induction readFrom pages i read with
  | case1 i read read' more ih =>
    have here : i < pages.length := by omega
    have split : pages.drop i = pages[i] :: pages.drop (i + 1) := List.drop_eq_getElem_cons here
    rw [ih, split]
    simp [read', List.getElem?_eq_getElem here]
    rw [split, List.flatten_cons]
  | case2 i read read' last =>
    by_cases here : i < pages.length
    · rw [List.drop_eq_getElem_cons here, List.drop_eq_nil_of_le (by omega)]
      simp [read', List.getElem?_eq_getElem here]
    · rw [List.drop_eq_nil_of_le (by omega)]
      simp [read', List.getElem?_eq_none (by omega : pages.length ≤ i)]

theorem every_page_is_read (pages : List (List Item)) :
    readFrom pages 0 [] = pages.flatten := by
  simp [reads_the_rest]
