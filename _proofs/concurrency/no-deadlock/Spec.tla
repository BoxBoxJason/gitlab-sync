---- MODULE Spec ----
(* The bounded resources of a run and the order each kind of task takes them in,
   with source and destination on one server (shared API slots).

   repo:  cache entry mutex, then a probe slot (an API slot), released before a
          git slot is taken (MirrorRepo). With the git slot, the lock of the
          opened protections, then one API slot at a time, before the push and
          after it (openedProtections).
   asset: asset transfer slot, then an API slot for the download, released
          before another one for the upload (copyReleaseAssetFile).
   group: muEnsureGroups, then one API slot at a time (ensureGroup).
   api:   one API slot (limitedTransport).
   signal: the lock of the opened protections, then one API slot at a time
          (interrupt). *)
EXTENDS Naturals, Sequences, FiniteSets
CONSTANTS Tasks, ApiSlots, GitSlots, AssetSlots, Kind, r1, r2, a1, a2, g1, g2, p1, p2, s1

VARIABLES step, held
vars == <<step, held>>

Capacity == [api |-> ApiSlots, git |-> GitSlots, asset |-> AssetSlots, cache |-> 1, groups |-> 1, protections |-> 1]

Program(k) ==
  CASE k = "repo"  -> <<<<"+", "cache">>, <<"+", "api">>, <<"-", "api">>, <<"+", "git">>,
                       <<"+", "protections">>, <<"+", "api">>, <<"-", "api">>, <<"-", "protections">>,
                       <<"+", "protections">>, <<"+", "api">>, <<"-", "api">>, <<"-", "protections">>,
                       <<"-", "git">>, <<"-", "cache">>>>
    [] k = "asset" -> <<<<"+", "asset">>, <<"+", "api">>, <<"-", "api">>, <<"+", "api">>, <<"-", "api">>, <<"-", "asset">>>>
    [] k = "group" -> <<<<"+", "groups">>, <<"+", "api">>, <<"-", "api">>, <<"+", "api">>, <<"-", "api">>, <<"-", "groups">>>>
    [] k = "api"   -> <<<<"+", "api">>, <<"-", "api">>>>
    [] k = "signal" -> <<<<"+", "protections">>, <<"+", "api">>, <<"-", "api">>, <<"-", "protections">>>>

Holders(r) == {t \in Tasks: r \in held[t]}

Init == step = [t \in Tasks |-> 1] /\ held = [t \in Tasks |-> {}]

Run(t) ==
  LET program == Program(Kind[t]) IN
  /\ step[t] <= Len(program)
  /\ LET op == program[step[t]][1]
         r  == program[step[t]][2] IN
     IF op = "+"
     THEN Cardinality(Holders(r)) < Capacity[r] /\ held' = [held EXCEPT ![t] = @ \cup {r}]
     ELSE held' = [held EXCEPT ![t] = @ \ {r}]
  /\ step' = [step EXCEPT ![t] = @ + 1]

Done == \A t \in Tasks: step[t] > Len(Program(Kind[t]))

Next == (\E t \in Tasks: Run(t)) \/ (Done /\ UNCHANGED vars)
Spec == Init /\ [][Next]_vars

Bounded == \A r \in DOMAIN Capacity: Cardinality(Holders(r)) <= Capacity[r]
====
