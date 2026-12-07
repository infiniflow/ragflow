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
(* Expected result: PASS.                                                   *)
(***************************************************************************)
EXTENDS Naturals, TLC

States == {"Running", "Cancelling", "Done", "Handled"}
Modes == {"Immediate", "Graceful"}

VARIABLES st, mode, escalated, doneClosed, interruptSent
vars == <<st, mode, escalated, doneClosed, interruptSent>>

TypeOK ==
    /\ st \in States
    /\ mode \in Modes
    /\ escalated \in BOOLEAN
    /\ doneClosed \in BOOLEAN
    /\ interruptSent \in BOOLEAN

Init ==
    /\ st = "Running"
    /\ mode = "Immediate"
    /\ escalated = FALSE
    /\ doneClosed = FALSE
    /\ interruptSent = FALSE

Join(a, b) == IF a = "Immediate" \/ b = "Immediate" THEN "Immediate" ELSE "Graceful"

(* buildCancelFunc on stRunning: CAS to Cancelling, set the requested mode;
   an Immediate request additionally runs triggerImmediate. *)
CancelReq(m) ==
    /\ st = "Running"
    /\ st' = "Cancelling"
    /\ mode' = m
    /\ escalated' = (m = "Immediate")
    /\ interruptSent' = (m = "Immediate")
    /\ doneClosed' = doneClosed

(* buildCancelFunc on stCancelling: join modes; Immediate triggers escalation. *)
CancelJoin(m) ==
    /\ st = "Cancelling"
    /\ mode' = Join(mode, m)
    /\ escalated' = (escalated \/ (Join(mode, m) = "Immediate"))
    /\ interruptSent' = (interruptSent \/ (Join(mode, m) = "Immediate"))
    /\ UNCHANGED <<st, doneClosed>>

(* startTimeout deadline expiry: escalate to immediate, state unchanged. *)
TimeoutEscalate ==
    /\ st = "Cancelling"
    /\ escalated' = TRUE
    /\ mode' = "Immediate"
    /\ interruptSent' = TRUE
    /\ UNCHANGED <<st, doneClosed>>

(* markDone: execution ended (normally or after cancel), CAS from either
   Running or Cancelling; doneChan closed exactly once. *)
MarkDone ==
    /\ st \in {"Running", "Cancelling"}
    /\ st' = "Done"
    /\ doneClosed' = TRUE
    /\ UNCHANGED <<mode, escalated, interruptSent>>

(* markHandled: the agent loop consumed the cancel and produced CancelError;
   only legal from Cancelling. *)
MarkHandled ==
    /\ st = "Cancelling"
    /\ st' = "Handled"
    /\ doneClosed' = TRUE
    /\ UNCHANGED <<mode, escalated, interruptSent>>

Next ==
    \/ \E m \in Modes: CancelReq(m) \/ CancelJoin(m)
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
