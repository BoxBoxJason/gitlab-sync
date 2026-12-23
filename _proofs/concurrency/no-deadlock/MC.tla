---- MODULE MC ----
EXTENDS Spec, TLC
MCKind == r1 :> "repo" @@ r2 :> "repo" @@ a1 :> "asset" @@ a2 :> "asset" @@
          g1 :> "group" @@ g2 :> "group" @@ p1 :> "api" @@ p2 :> "api" @@ s1 :> "signal"
====
