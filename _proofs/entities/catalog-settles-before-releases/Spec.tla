---- MODULE Spec ----
(* UpdateProjectFromSource: the project tasks run concurrently, then the releases
   are mirrored. GitLab refuses the releases of a project left in the catalog. *)
EXTENDS Naturals
CONSTANTS Tasks, Catalog
VARIABLES pc, waiting, catalog, main

vars == <<pc, waiting, catalog, main>>

(* The project is in the catalog, and the mapping takes it out. *)
Init == /\ pc = [t \in Tasks |-> "running"] /\ waiting = 3
        /\ catalog = "enabled" /\ main = "wait"

(* The request may fail, which leaves the project in the catalog. *)
Request(t) == /\ pc[t] = "running" /\ pc' = [pc EXCEPT ![t] = "returned"]
              /\ IF t = Catalog THEN catalog' \in {"disabled", "failed"}
                                ELSE UNCHANGED catalog
              /\ UNCHANGED <<waiting, main>>
Done(t) == /\ pc[t] = "returned" /\ pc' = [pc EXCEPT ![t] = "done"]
           /\ waiting' = waiting - 1 /\ UNCHANGED <<catalog, main>>
Wait == /\ main = "wait" /\ waiting = 0 /\ main' = "releases"
        /\ UNCHANGED <<pc, waiting, catalog>>

Next == \/ \E t \in Tasks: Request(t) \/ Done(t)
        \/ Wait
        \/ main = "releases" /\ UNCHANGED vars

Spec == Init /\ [][Next]_vars

SettledBeforeReleases == main = "releases" => catalog /= "enabled"
====
