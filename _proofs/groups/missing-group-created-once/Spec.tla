---- MODULE Spec ----
(* EnsureParentNamespaceID: concurrent project creations sharing a missing
   parent. The cache is read without the mutex, then again under it. *)
EXTENDS Naturals
CONSTANTS Procs
VARIABLES cached, creations, mutex, pc

vars == <<cached, creations, mutex, pc>>
Nobody == "nobody"

Init == cached = FALSE /\ creations = 0 /\ mutex = Nobody /\ pc = [p \in Procs |-> "fast"]

To(p, l) == pc' = [pc EXCEPT ![p] = l]

Fast(p) == pc[p] = "fast" /\ To(p, IF cached THEN "done" ELSE "lock")
           /\ UNCHANGED <<cached, creations, mutex>>
Lock(p) == pc[p] = "lock" /\ mutex = Nobody /\ mutex' = p /\ To(p, "check")
           /\ UNCHANGED <<cached, creations>>
Check(p) == pc[p] = "check" /\ To(p, IF cached THEN "unlock" ELSE "create")
            /\ UNCHANGED <<cached, creations, mutex>>
(* The creation may fail, which leaves the group missing for the next one. *)
Create(p) == pc[p] = "create" /\ To(p, "unlock")
             /\ \/ cached' = TRUE /\ creations' = creations + 1
                \/ UNCHANGED <<cached, creations>>
             /\ UNCHANGED mutex
Unlock(p) == pc[p] = "unlock" /\ mutex' = Nobody /\ To(p, "done")
             /\ UNCHANGED <<cached, creations>>

Next == \/ \E p \in Procs: Fast(p) \/ Lock(p) \/ Check(p) \/ Create(p) \/ Unlock(p)
        \/ (\A p \in Procs: pc[p] = "done") /\ UNCHANGED vars

Spec == Init /\ [][Next]_vars

CreatedAtMostOnce == creations <= 1
====
