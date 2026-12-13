---- MODULE Spec ----
(* The cache entry lock file (acquireFileLock, breakStaleLock). No run died: the lock file
   starts absent. A process creates it exclusively;
   finding it held, it reads its age, then renames whatever is at the path.
   Heartbeats keep the lock of a live holder fresh. *)
EXTENDS Naturals
CONSTANTS Procs, BreaksStale
VARIABLES file, pc

vars == <<file, pc>>
Dead == "dead"
Free == "free"

Init == file = Free /\ pc = [p \in Procs |-> "try"]

Create(p) == /\ pc[p] = "try" /\ file = Free
             /\ file' = p /\ pc' = [pc EXCEPT ![p] = "held"]

(* os.Stat found a lock nobody refreshes any more. *)
SeeStale(p) == /\ BreaksStale /\ pc[p] = "try" /\ file = Dead
               /\ pc' = [pc EXCEPT ![p] = "break"] /\ UNCHANGED file

(* os.Rename acts on the path, not on the file that was read. *)
Break(p) == /\ pc[p] = "break"
            /\ file' = Free /\ pc' = [pc EXCEPT ![p] = "try"]

Release(p) == /\ pc[p] = "held"
              /\ file' = Free /\ pc' = [pc EXCEPT ![p] = "done"]

Next == \/ \E p \in Procs: Create(p) \/ SeeStale(p) \/ Break(p) \/ Release(p)
        \/ (\A p \in Procs: pc[p] = "done") /\ UNCHANGED vars

Spec == Init /\ [][Next]_vars

MutualExclusion == \A p, q \in Procs: pc[p] = "held" /\ pc[q] = "held" => p = q
====
