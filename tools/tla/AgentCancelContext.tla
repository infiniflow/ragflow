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

(* buildCancelFunc on stRunning: CAS to Cancelling and set the requested mode.
   An Immediate request additionally runs triggerImmediate, but that is a
   later, separate step (see Escalate / InterruptPublish). *)
CancelReq(m) ==
    /\ st = "Running"
    /\ st' = "Cancelling"
    /\ mode' = m
    /\ pending' = "None"
    /\ UNCHANGED <<escalated, doneClosed, interruptSent>>

(* buildCancelFunc on stCancelling, first step: read the current mode and
   compute the join. The timeout goroutine can escalate before the store. *)
JoinRead(m) ==
    /\ st = "Cancelling"
    /\ pending' = Join(mode, m)
    /\ UNCHANGED <<st, mode, escalated, doneClosed, interruptSent>>

(* buildCancelFunc on stCancelling, second step: store the joined mode. The
   caller runs triggerImmediate afterwards when the stored mode is Immediate;
   that escalation is modelled by the separate Escalate/InterruptPublish
   steps, because triggerImmediate stores `escalated` before sendInterrupt
   publishes the interrupt (cancel.go). *)
JoinStore ==
    /\ st = "Cancelling"
    /\ pending \in Modes
    /\ mode' = IF MonotonicJoin /\ mode = "Immediate" THEN "Immediate" ELSE pending
    /\ pending' = "None"
    /\ UNCHANGED <<st, escalated, doneClosed, interruptSent>>

(* triggerImmediate, first store: mark the context escalated. Both the
   timeout goroutine and an Immediate request take this step; the model does
   not track whether a timeout was armed, so it is enabled for any cancelling
   context (a conservative over-approximation). createError reads `escalated`
   under cancelMu, so an observer can see escalated = TRUE while
   interruptSent = FALSE. *)
Escalate ==
    /\ st = "Cancelling"
    /\ ~escalated
    /\ escalated' = TRUE
    /\ UNCHANGED <<st, mode, doneClosed, interruptSent, pending>>

(* triggerImmediate, second store: set the mode to Immediate. In Go this is
   cc.setMode(CancelImmediate), which overwrites a concurrent blind join. *)
SetModeImmediate ==
    /\ st = "Cancelling"
    /\ escalated
    /\ mode' = "Immediate"
    /\ UNCHANGED <<st, escalated, doneClosed, interruptSent, pending>>

(* triggerImmediate, third store: publish the interrupt. In Go sendInterrupt
   always follows setMode(CancelImmediate), so it requires the Immediate mode;
   the only way to end with interruptSent = TRUE and a graceful mode is a
   later blind JoinStore. *)
InterruptPublish ==
    /\ st = "Cancelling"
    /\ escalated
    /\ mode = "Immediate"
    /\ ~interruptSent
    /\ interruptSent' = TRUE
    /\ UNCHANGED <<st, mode, escalated, doneClosed, pending>>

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
    \/ Escalate \/ SetModeImmediate \/ InterruptPublish
    \/ MarkDone \/ MarkHandled

Spec == Init /\ [][Next]_vars

(* doneChan is closed exactly in the terminal states. *)
DoneClosedIffTerminal == doneClosed <=> st \in {"Done", "Handled"}

(* A cancel can only be handled after it was requested. *)
HandledOnlyAfterCancel == [][(st' = "Handled") => (st = "Cancelling")]_vars

(* Terminal states are absorbing: no late cancel reopens the context. *)
TerminalAbsorption == [][(st \in {"Done", "Handled"}) => (st' = st)]_vars

(* A published interrupt always carries the Immediate mode. `escalated` alone
   is deliberately not paired with `interruptSent`: triggerImmediate stores
   `escalated` before sendInterrupt, and createError can observe that
   intermediate state, so the model includes it. The boundary the property
   checks is interrupt publication, not escalation start. *)
EscalationConsistency == interruptSent => mode = "Immediate"

=============================================================================
