---- MODULE Spec ----
(* The cache entry lock (acquireFileLock): an exclusive lock the operating system
   holds on the lock file for one process at a time. The file is never removed,
   so every process locks the same one. A process may die at any point, and the
   system then releases what it held. *)
CONSTANTS Procs
VARIABLES owner, pc

vars == <<owner, pc>>
Free == "free"

Init == owner = Free /\ pc = [p \in Procs |-> "try"]

(* flock or LockFileEx, which fails instead of waiting. *)
Lock(p) == /\ pc[p] = "try" /\ owner = Free
           /\ owner' = p /\ pc' = [pc EXCEPT ![p] = "held"]

Release(p) == /\ pc[p] = "held"
              /\ owner' = Free /\ pc' = [pc EXCEPT ![p] = "done"]

Die(p) == /\ pc[p] # "done"
          /\ owner' = IF owner = p THEN Free ELSE owner
          /\ pc' = [pc EXCEPT ![p] = "done"]

Next == \/ \E p \in Procs: Lock(p) \/ Release(p) \/ Die(p)
        \/ (\A p \in Procs: pc[p] = "done") /\ UNCHANGED vars

Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

MutualExclusion == \A p, q \in Procs: pc[p] = "held" /\ pc[q] = "held" => p = q

(* A dead process never keeps the lock. *)
NoOrphanLock == owner # Free => pc[owner] = "held"
====
