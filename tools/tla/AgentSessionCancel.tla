---------------------------- MODULE AgentSessionCancel ----------------------------
(***************************************************************************)
(* Implicit state machine: ordinary-Agent session cancel via the            *)
(* distributed active-run lease (machine 11 in the inventory).              *)
(*                                                                          *)
(* Code under model:                                                        *)
(*   internal/agent/canvas/run_tracker.go                                   *)
(*     RegisterActiveSession      - atomic: refuse if leased, DEL stale     *)
(*                                  cancel marker, stamp token              *)
(*     RequestCancelActiveSession - SET marker only while token owns lease  *)
(*     ReleaseActiveSession       - DEL lease + marker only while token owns*)
(*   internal/service/agent.go                                              *)
(*     RunAgent registration + WatchCancel + initial CancelRequested check  *)
(*     CancelSessionRun - local requestCancel + token-guarded publish       *)
(*                                                                          *)
(* CONSTANT selects the design:                                             *)
(*   TokenGuarded - TRUE (current code): publish requires the live token;   *)
(*                  registration atomically clears any stale marker.        *)
(*                  FALSE (hypothetical detached flag, the ingestion #23266 *)
(*                  shape): publish lands regardless of ownership and       *)
(*                  registration does not clear it.                         *)
(***************************************************************************)
EXTENDS Naturals, TLC

CONSTANT TokenGuarded
ASSUME TokenGuarded \in BOOLEAN

Tokens == {"t1", "t2"}

VARIABLES reg, marker, cancelFor, live, aborted, mismatch
vars == <<reg, marker, cancelFor, live, aborted, mismatch>>

TypeOK ==
    /\ reg \in (Tokens \union {"none"})
    /\ marker \in BOOLEAN
    /\ cancelFor \in (Tokens \union {"none"})
    /\ live \subseteq Tokens
    /\ aborted \in (Tokens \union {"none"})
    /\ mismatch \in BOOLEAN

Init ==
    /\ reg = "none"
    /\ marker = FALSE
    /\ cancelFor = "none"
    /\ live = {}
    /\ aborted = "none"
    /\ mismatch = FALSE

Register(t) ==
    /\ reg = "none"
    /\ reg' = t
    /\ live' = live \union {t}
    /\ IF TokenGuarded THEN marker' = FALSE ELSE marker' = marker
    /\ cancelFor' = cancelFor
    /\ aborted' = aborted
    /\ mismatch' = mismatch

Cancel(t) ==
    /\ IF TokenGuarded THEN reg = t ELSE TRUE
    /\ marker' = TRUE
    /\ cancelFor' = t
    /\ reg' = reg
    /\ live' = live
    /\ aborted' = aborted
    /\ mismatch' = mismatch

Observe(t) ==
    /\ t \in live
    /\ marker = TRUE
    /\ aborted' = t
    /\ mismatch' = (mismatch \/ (t # cancelFor))
    /\ live' = live \ {t}
    /\ reg' = reg
    /\ marker' = marker
    /\ cancelFor' = cancelFor

Release(t) ==
    /\ reg = t
    /\ reg' = "none"
    /\ marker' = FALSE
    /\ live' = live \ {t}
    /\ cancelFor' = cancelFor
    /\ aborted' = aborted
    /\ mismatch' = mismatch

Finish(t) ==
    /\ t \in live
    /\ live' = live \ {t}
    /\ reg' = reg
    /\ marker' = marker
    /\ cancelFor' = cancelFor
    /\ aborted' = aborted
    /\ mismatch' = mismatch

Next ==
    \/ \E t \in Tokens : Register(t)
    \/ \E t \in Tokens : Cancel(t)
    \/ \E t \in Tokens : Observe(t)
    \/ \E t \in Tokens : Release(t)
    \/ \E t \in Tokens : Finish(t)

(* An abort must hit the run its cancel was published for. The check is
   recorded at observation time: comparing the latest abort with the latest
   cancel would flag correctly targeted successive cancellations. *)
NoCrossRunAbort == ~mismatch

Spec == Init /\ [][Next]_vars

=============================================================================
