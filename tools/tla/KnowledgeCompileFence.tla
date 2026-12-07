---------------------------- MODULE KnowledgeCompileFence ----------------------------
(***************************************************************************)
(* Implicit state machine: knowledge-compile dataset claim lease + rebuild  *)
(* barrier (machine 12 in the inventory).                                   *)
(*                                                                          *)
(* Code under model:                                                        *)
(*   internal/ingestion/knowledge_compile/scheduler.go                      *)
(*     TryClaim/claimRow - FOR UPDATE claim, token + lease stamped          *)
(*     Ack             - token-checked under the row lock                   *)
(*     TouchClaim      - token-guarded lease refresh                        *)
(*     reclaimOne      - expired-lease reclaim back to backlog              *)
(*     CancelInflight  - drops the live claim (token intentionally NOT      *)
(*                       checked; workers re-check inside the write lock)   *)
(*     WithDatasetLock - per-dataset row lock fencing every destructive write*)
(*   internal/ingestion/knowledge_compile/consumer.go                       *)
(*     processClaim heartbeat, withWriteLock token re-check, RebuildDataset *)
(*                                                                          *)
(* `data` is the generation of merged rows in the store; `tok` is the claim *)
(* token on the dataset row (0 = none). A rebuild cancels the claim and     *)
(* clears the store; a stale worker must never repopulate cleared state.    *)
(*                                                                          *)
(* CONSTANT selects the design:                                             *)
(*   Fenced - TRUE (current code): every destructive write re-checks the    *)
(*            claim token inside the dataset row lock.                      *)
(*            FALSE (hypothetical unfenced): writes land by status alone.   *)
(***************************************************************************)
EXTENDS Naturals, TLC, FiniteSets

CONSTANT Fenced
ASSUME Fenced \in BOOLEAN

Workers == {"w1", "w2"}
MaxTok == 2
Toks == 0..MaxTok

VARIABLES state, tok, next, lease, live, data, landed, clearGen
vars == <<state, tok, next, lease, live, data, landed, clearGen>>

TypeOK ==
    /\ state \in {"pending", "running", "completed"}
    /\ tok \in Toks
    /\ next \in 1..(MaxTok + 1)
    /\ lease \in BOOLEAN
    /\ live \subseteq (Workers \X Toks)
    /\ data \in Toks
    /\ landed \in Toks
    /\ clearGen \in 0..(MaxTok + 1)

Init ==
    /\ state = "pending"
    /\ tok = 0
    /\ next = 1
    /\ lease = FALSE
    /\ live = {}
    /\ data = 0
    /\ landed = 0
    /\ clearGen = 0

Claim(w) ==
    /\ state = "pending"
    /\ tok = 0
    /\ next <= MaxTok
    /\ state' = "running"
    /\ tok' = next
    /\ next' = next + 1
    /\ lease' = TRUE
    /\ live' = live \union {<<w, next>>}
    /\ data' = data
    /\ landed' = landed
    /\ clearGen' = clearGen

Crash(w, t) ==
    /\ <<w, t>> \in live
    /\ live' = live \ {<<w, t>>}
    /\ state' = state
    /\ tok' = tok
    /\ next' = next
    /\ lease' = lease
    /\ data' = data
    /\ landed' = landed
    /\ clearGen' = clearGen

(* A live owner refreshes the lease, so expiry implies the owner is gone. *)
Expire ==
    /\ lease = TRUE
    /\ \A e \in live : e[2] # tok
    /\ lease' = FALSE
    /\ state' = state
    /\ tok' = tok
    /\ next' = next
    /\ live' = live
    /\ data' = data
    /\ landed' = landed
    /\ clearGen' = clearGen

Reclaim ==
    /\ state = "running"
    /\ lease = FALSE
    /\ state' = "pending"
    /\ tok' = 0
    /\ lease' = FALSE
    /\ next' = next
    /\ live' = live
    /\ data' = data
    /\ landed' = landed
    /\ clearGen' = clearGen

(* RebuildDataset: CancelInflight + store clear. The cancel invalidates the
   token first, so any worker write between cancel and clear is fenced out;
   modelled atomically under the dataset row lock. *)
Rebuild ==
    /\ state = "running"
    /\ state' = "pending"
    /\ tok' = 0
    /\ lease' = FALSE
    /\ data' = 0
    /\ next' = next
    /\ live' = live
    /\ landed' = landed
    /\ clearGen' = next

(* withWriteLock: destructive merge. Fenced design re-checks the token; the
   unfenced variant writes by liveness alone. *)
Write(w, t) ==
    /\ <<w, t>> \in live
    /\ IF Fenced THEN tok = t ELSE TRUE
    /\ data' = t
    /\ state' = state
    /\ tok' = tok
    /\ next' = next
    /\ lease' = lease
    /\ live' = live
    /\ landed' = landed
    /\ clearGen' = clearGen

Ack(w, t) ==
    /\ <<w, t>> \in live
    /\ live' = live \ {<<w, t>>}
    /\ IF state = "running" /\ tok = t
       THEN /\ state' = "completed"
            /\ landed' = t
            /\ tok' = 0
            /\ lease' = FALSE
       ELSE /\ state' = state
            /\ tok' = tok
            /\ lease' = lease
            /\ landed' = landed
    /\ next' = next
    /\ data' = data
    /\ clearGen' = clearGen

Next ==
    \/ \E w \in Workers : Claim(w)
    \/ \E w \in Workers, t \in Toks : Crash(w, t)
    \/ \E w \in Workers, t \in Toks : Write(w, t)
    \/ \E w \in Workers, t \in Toks : Ack(w, t)
    \/ Expire
    \/ Reclaim
    \/ Rebuild

(* Merged data was written by a claim issued at or after the last rebuild
   clear: a stale worker never repopulates cleared state. *)
DataGeneration == data = 0 \/ data >= clearGen

(* A landed ack is never older than a still-live newer claim. *)
NoStaleAck == landed = 0 \/ \A e \in live : e[2] <= landed

CompletedAbsorption == [][state = "completed" => state' = "completed"]_vars

Spec == Init /\ [][Next]_vars

=============================================================================
