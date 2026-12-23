---- MODULE Spec ----
(* openedProtections: each project opens a protection rule, pushes, then restores the
   rule (pushThroughGate). A signal may come at any time: its handler restores every
   opened rule, then exits the process, whatever the projects are doing.

   A request is sent, then answered, with the lock held. An opening is accepted, refused
   (nothing changed) or unanswered (it may have been applied). A failed restoration is
   reported. Not covered: a process killed (SIGKILL, second signal, crash), and someone
   else editing the rules during the run. *)
EXTENDS FiniteSets
CONSTANTS Projects, Nobody, Handler
VARIABLES pc, lock, force, tracked, reported, interrupted, handler, exited

vars == <<pc, lock, force, tracked, reported, interrupted, handler, exited>>

(* The rules opened by the run are those that did not allow force pushes. *)
Init == /\ pc = [p \in Projects |-> "open"] /\ lock = Nobody
        /\ force = [p \in Projects |-> FALSE] /\ tracked = {} /\ reported = {}
        /\ interrupted = FALSE /\ handler = "waiting" /\ exited = FALSE

OpenSent(p) ==
  /\ pc[p] = "open" /\ lock = Nobody
  /\ IF interrupted
     THEN pc' = [pc EXCEPT ![p] = "push"] /\ UNCHANGED <<lock, tracked>>
     ELSE /\ pc' = [pc EXCEPT ![p] = "opening"] /\ lock' = p
          /\ tracked' = tracked \cup {p}
  /\ UNCHANGED <<force, reported, interrupted, handler, exited>>

OpenAnswered(p) ==
  /\ pc[p] = "opening" /\ pc' = [pc EXCEPT ![p] = "push"] /\ lock' = Nobody
  /\ \/ force' = [force EXCEPT ![p] = TRUE] /\ UNCHANGED tracked
     \/ tracked' = tracked \ {p} /\ UNCHANGED force
     \/ UNCHANGED <<force, tracked>>
  /\ UNCHANGED <<reported, interrupted, handler, exited>>

(* Succeeds or fails: the restoration follows either way. *)
Push(p) == /\ pc[p] = "push" /\ pc' = [pc EXCEPT ![p] = "restore"]
           /\ UNCHANGED <<lock, force, tracked, reported, interrupted, handler, exited>>

RestoreSent(p) ==
  /\ pc[p] = "restore" /\ lock = Nobody
  /\ IF p \in tracked
     THEN pc' = [pc EXCEPT ![p] = "restoring"] /\ lock' = p
     ELSE pc' = [pc EXCEPT ![p] = "done"] /\ UNCHANGED lock
  /\ UNCHANGED <<force, tracked, reported, interrupted, handler, exited>>

(* The answer to the restoration of the rule of p. *)
Answer(p) == /\ tracked' = tracked \ {p}
             /\ \/ force' = [force EXCEPT ![p] = FALSE] /\ UNCHANGED reported
                \/ reported' = reported \cup {p} /\ UNCHANGED force

RestoreAnswered(p) ==
  /\ pc[p] = "restoring" /\ pc' = [pc EXCEPT ![p] = "done"] /\ lock' = Nobody
  /\ Answer(p) /\ UNCHANGED <<interrupted, handler, exited>>

Interrupt ==
  /\ handler = "waiting" /\ lock = Nobody
  /\ handler' = "restoring" /\ lock' = Handler /\ interrupted' = TRUE
  /\ UNCHANGED <<pc, force, tracked, reported, exited>>
HandlerAnswered(p) ==
  /\ handler = "restoring" /\ p \in tracked
  /\ Answer(p) /\ UNCHANGED <<pc, lock, interrupted, handler, exited>>
HandlerDone ==
  /\ handler = "restoring" /\ tracked = {}
  /\ handler' = "done" /\ lock' = Nobody
  /\ UNCHANGED <<pc, force, tracked, reported, interrupted, exited>>

Exit == /\ handler = "done" \/ \A p \in Projects: pc[p] = "done"
        /\ exited' = TRUE
        /\ UNCHANGED <<pc, lock, force, tracked, reported, interrupted, handler>>

Next == \/ /\ ~exited
           /\ \/ \E p \in Projects: \/ OpenSent(p) \/ OpenAnswered(p) \/ Push(p)
                                    \/ RestoreSent(p) \/ RestoreAnswered(p) \/ HandlerAnswered(p)
              \/ Interrupt \/ HandlerDone \/ Exit
        \/ exited /\ UNCHANGED vars

Spec == Init /\ [][Next]_vars

RestoredOrReported == exited => \A p \in Projects: force[p] => p \in reported
TrackedWhileOpen == \A p \in Projects: force[p] => p \in tracked \cup reported
====
