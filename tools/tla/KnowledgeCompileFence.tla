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
(*     CancelInflight  - drops the claim token; a token is cleared whether  *)
(*                       or not its lease is still live                     *)
(*     WithDatasetLock - per-dataset row lock fencing every destructive write*)
(*   internal/ingestion/knowledge_compile/consumer.go                       *)
(*     processClaim heartbeat, withWriteLock token re-check, RebuildDataset *)
(*                                                                          *)
(* `data` is the generation of merged rows in the store; `tok` is the claim *)
(* token on the dataset row (0 = none). A rebuild cancels the claim and     *)
(* clears the store; a stale worker must never repopulate cleared state.    *)
(*                                                                          *)
(* CONSTANTS select the design:                                             *)
(*   Fenced - TRUE (current code): every destructive write re-checks the    *)
(*            claim token inside the dataset row lock.                      *)
(*            FALSE (hypothetical unfenced): writes land by status alone.   *)
(*   RevokeExpiredClaim - TRUE (current code): CancelInflight clears a token *)
(*            even when its lease already expired.                          *)
(*            FALSE (pre-fix): an expired lease left the token in place, so *)
(*            a still-running worker could write after the clear.           *)
(*                                                                          *)
(* A completed dataset is not terminal: publishing new work returns it to  *)
(* pending, and RebuildDataset has no completed-state precondition. Both are *)
(* modelled (Publish, RebuildCancel); the property checked is that a        *)
(* completed dataset is never reopened directly into running.              *)
(*                                                                          *)
(* Known gap, surfaced by the split RebuildCancel/RebuildClear actions: the *)
(* cancel and the store clear are separate transactions. A claim taken      *)
(* between them gets a fresh token, passes the write-lock check, and can    *)
(* repopulate data the clear just removed. Only the in-process rebuild      *)
(* pause guards that window; other processes can claim. This is why        *)
(* KnowledgeCompileFence.cfg reports DataGeneration violated.               *)
(***************************************************************************)
EXTENDS Naturals, TLC, FiniteSets

CONSTANTS Fenced, RevokeExpiredClaim
ASSUME /\ Fenced \in BOOLEAN
       /\ RevokeExpiredClaim \in BOOLEAN

Workers == {"w1", "w2"}
MaxTok == 2
Toks == 0..MaxTok

VARIABLES state, tok, next, lease, live, data, landed, clearGen, rebuilding
vars == <<state, tok, next, lease, live, data, landed, clearGen, rebuilding>>

TypeOK ==
    /\ state \in {"pending", "running", "completed"}
    /\ tok \in Toks
    /\ next \in 1..(MaxTok + 1)
    /\ lease \in BOOLEAN
    /\ live \subseteq (Workers \X Toks)
    /\ data \in Toks
    /\ landed \in Toks
    /\ clearGen \in 0..(MaxTok + 1)
    /\ rebuilding \in BOOLEAN

Init ==
    /\ state = "pending"
    /\ tok = 0
    /\ next = 1
    /\ lease = FALSE
    /\ live = {}
    /\ data = 0
    /\ landed = 0
    /\ clearGen = 0
    /\ rebuilding = FALSE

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
    /\ rebuilding' = rebuilding

Crash(w, t) ==
    /\ <<w, t>> \in live
    /\ live' = live \ {<<w, t>>}
    /\ UNCHANGED <<state, tok, next, lease, data, landed, clearGen, rebuilding>>

(* Lease expiry. A lapsed lease does not prove the worker stopped: it may
   still be running without refreshing, exactly the case the fence must
   handle. *)
Expire ==
    /\ lease = TRUE
    /\ lease' = FALSE
    /\ UNCHANGED <<state, tok, next, live, data, landed, clearGen, rebuilding>>

Reclaim ==
    /\ state = "running"
    /\ lease = FALSE
    /\ state' = "pending"
    /\ tok' = 0
    /\ lease' = FALSE
    /\ UNCHANGED <<next, live, data, landed, clearGen, rebuilding>>

(* RebuildDataset step 1: CancelInflight. Rebuild has no completed-state
   precondition, so it also reopens a completed dataset. The token is cleared
   while the claim still owns it; the store is cleared in a later
   transaction. A claim from another process can land between these two
   steps. *)
RebuildCancel ==
    /\ state \in {"running", "completed"}
    /\ ~rebuilding
    /\ state' = "pending"
    /\ tok' = IF (RevokeExpiredClaim \/ lease) THEN 0 ELSE tok
    /\ lease' = FALSE
    /\ rebuilding' = TRUE
    /\ landed' = 0
    /\ UNCHANGED <<next, live, data, clearGen>>

(* RebuildDataset step 2: the store clear, under the dataset row lock. It
   removes whatever was written so far; it cannot fence a claim that started
   after RebuildCancel, because that claim holds a fresh token. *)
RebuildClear ==
    /\ rebuilding = TRUE
    /\ data' = 0
    /\ clearGen' = next
    /\ rebuilding' = FALSE
    /\ UNCHANGED <<state, tok, next, lease, live, landed>>

(* withWriteLock: destructive merge. Fenced design re-checks the token; the
   unfenced variant writes by liveness alone. *)
Write(w, t) ==
    /\ <<w, t>> \in live
    /\ IF Fenced THEN tok = t ELSE TRUE
    /\ data' = t
    /\ UNCHANGED <<state, tok, next, lease, live, landed, clearGen, rebuilding>>

(* New work is published: completed -> pending (scheduler.go). Publishing
   while running leaves the claim alone, so only the completed state is
   modelled. The publish takes the dataset row lock, which the rebuild also
   holds. *)
Publish ==
    /\ state = "completed"
    /\ ~rebuilding
    /\ state' = "pending"
    /\ landed' = 0
    /\ UNCHANGED <<tok, next, lease, live, data, clearGen, rebuilding>>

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
    /\ UNCHANGED <<next, data, clearGen, rebuilding>>

Next ==
    \/ \E w \in Workers : Claim(w)
    \/ \E w \in Workers, t \in Toks : Crash(w, t)
    \/ \E w \in Workers, t \in Toks : Write(w, t)
    \/ \E w \in Workers, t \in Toks : Ack(w, t)
    \/ Expire
    \/ Reclaim
    \/ Publish
    \/ RebuildCancel
    \/ RebuildClear

(* Merged data was written by a claim issued at or after the last rebuild
   clear: a stale worker never repopulates cleared state. *)
DataGeneration == data = 0 \/ data >= clearGen

(* A landed ack is never older than a still-live newer claim, within one
   dataset lifecycle: publishing new work or starting a rebuild resets the
   ack generation, so the property compares claims of the same lifecycle. *)
NoStaleAck == landed = 0 \/ \A e \in live : e[2] <= landed

(* Completed is not absorbing at the dataset level: publishing new work and
   rebuilding both reopen it. The guarantee is that it is never reopened
   directly into running -- every reopen goes through pending, so a new claim
   is issued and the write fence applies. *)
CompletedReopensThroughPending ==
    [][(state = "completed" /\ state' # "completed") => state' = "pending"]_vars

Spec == Init /\ [][Next]_vars

=============================================================================
