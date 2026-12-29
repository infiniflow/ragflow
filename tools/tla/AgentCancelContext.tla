--------------------------- MODULE AgentCancelContext ---------------------------
(***************************************************************************)
(* Implicit state machine: harness agent cancellation.                      *)
(*                                                                          *)
(* Code under model: internal/harness/core/cancel.go                        *)
(*   cancelContext: stRunning / stCancelling / stDone / stCancelHandled,    *)
(*   buildCancelFunc / triggerCancel / triggerImmediate / markDone /        *)
(*   markHandled / startTimeout escalation.                                 *)
(*                                                                          *)
(* Abstraction: the graceful mode bitset (CancelAfterChatModel |            *)
(* CancelAfterToolCalls) is collapsed to "Graceful"; join with Immediate    *)
(* stays Immediate, matching the join() helper. Channel closes are modelled *)
(* by doneClosed / interruptSent. Parent/child recursive propagation is     *)
(* abstracted away (each context is checked in isolation).                  *)
(*                                                                          *)
(* The join is split into JoinRead and JoinStore because buildCancelFunc    *)
(* reads the mode, computes the join, and stores it while the timeout       *)
(* goroutine may escalate to Immediate in between without holding          *)
(* cancelMu.                                                                *)
(*                                                                          *)
(* CONSTANT MonotonicJoin selects the design:                               *)
(*   FALSE (current): the store writes the joined mode blindly, so a join   *)
(*          can overwrite a concurrent timeout escalation with Graceful     *)
(*          while interruptSent stays TRUE.                                 *)
(*   TRUE (fix): the store refuses to downgrade an already-Immediate mode   *)
(*          (compare-and-swap on the mode), matching cancel.go.             *)
(***************************************************************************)
EXTENDS Naturals, TLC

CONSTANT MonotonicJoin
ASSUME MonotonicJoin \in BOOLEAN

States == {"Running", "Cancelling", "Done", "Handled"}
Modes == {"Immediate", "Graceful"}

VARIABLES st, mode, escalated, doneClosed, interruptSent, pending
vars == <<st, mode, escalated, doneClosed, interruptSent, pending>>

TypeOK ==
    /\ st \in States
    /\ mode \in Modes
    /\ escalated \in BOOLEAN
    /\ doneClosed \in BOOLEAN
    /\ interruptSent \in BOOLEAN
    /\ pending \in (Modes \union {"None"})

Init ==
    /\ st = "Running"
    /\ mode = "Immediate"
    /\ escalated = FALSE
    /\ doneClosed = FALSE
    /\ interruptSent = FALSE
    /\ pending = "None"

Join(a, b) == IF a = "Immediate" \/ b = "Immediate" THEN "Immediate" ELSE "Graceful"

(* buildCancelFunc on stRunning: CAS to Cancelling, set the requested mode;
   an Immediate request additionally runs triggerImmediate. *)
CancelReq(m) ==
    /\ st = "Running"
    /\ st' = "Cancelling"
    /\ mode' = m
    /\ escalated' = (m = "Immediate")
    /\ interruptSent' = (m = "Immediate")
    /\ pending' = "None"
    /\ doneClosed' = doneClosed

(* buildCancelFunc on stCancelling, first step: read the current mode and
   compute the join. The timeout goroutine can escalate before the store. *)
JoinRead(m) ==
    /\ st = "Cancelling"
    /\ pending' = Join(mode, m)
    /\ UNCHANGED <<st, mode, escalated, doneClosed, interruptSent>>

(* buildCancelFunc on stCancelling, second step: store the joined mode and
   escalate when the stored mode is Immediate. *)
JoinStore ==
    /\ st = "Cancelling"
    /\ pending \in Modes
    /\ mode' = IF MonotonicJoin /\ mode = "Immediate" THEN "Immediate" ELSE pending
    /\ escalated' = (escalated \/ (mode' = "Immediate"))
    /\ interruptSent' = (interruptSent \/ (mode' = "Immediate"))
    /\ pending' = "None"
    /\ UNCHANGED <<st, doneClosed>>

(* startTimeout deadline expiry: escalate to immediate, state unchanged. *)
TimeoutEscalate ==
    /\ st = "Cancelling"
    /\ escalated' = TRUE
    /\ mode' = "Immediate"
    /\ interruptSent' = TRUE
    /\ UNCHANGED <<st, doneClosed, pending>>

(* markDone: execution ended (normally or after cancel), CAS from either
   Running or Cancelling; doneChan closed exactly once. *)
MarkDone ==
    /\ st \in {"Running", "Cancelling"}
    /\ st' = "Done"
    /\ doneClosed' = TRUE
    /\ UNCHANGED <<mode, escalated, interruptSent, pending>>

(* markHandled: the agent loop consumed the cancel and produced CancelError;
   only legal from Cancelling. *)
MarkHandled ==
    /\ st = "Cancelling"
    /\ st' = "Handled"
    /\ doneClosed' = TRUE
    /\ UNCHANGED <<mode, escalated, interruptSent, pending>>

Next ==
    \/ \E m \in Modes: CancelReq(m) \/ JoinRead(m)
    \/ JoinStore
    \/ TimeoutEscalate \/ MarkDone \/ MarkHandled

Spec == Init /\ [][Next]_vars

(* doneChan is closed exactly in the terminal states. *)
DoneClosedIffTerminal == doneClosed <=> st \in {"Done", "Handled"}

(* A cancel can only be handled after it was requested. *)
HandledOnlyAfterCancel == [][(st' = "Handled") => (st = "Cancelling")]_vars

(* Terminal states are absorbing: no late cancel reopens the context. *)
TerminalAbsorption == [][(st \in {"Done", "Handled"}) => (st' = st)]_vars

(* Immediate interrupt is the only escalation path and always sets the mode. *)
EscalationConsistency == (escalated => interruptSent) /\ (interruptSent => mode = "Immediate")

=============================================================================
