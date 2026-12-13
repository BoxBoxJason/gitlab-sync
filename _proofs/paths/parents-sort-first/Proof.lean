/-!
`CreateGroups` creates parent groups before their children: in the byte order
`slices.Sort` uses, a path precedes every path that extends it.
-/

theorem prefix_sorts_first (parent : List UInt8) (c : UInt8) (rest : List UInt8) :
    List.Lex (· < ·) parent (parent ++ c :: rest) := by
  induction parent with
  | nil => exact List.Lex.nil
  | cons x xs ih => exact List.Lex.cons ih
