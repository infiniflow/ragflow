---------------------------- MODULE SyncTaskLifecycle ----------------------------
(***************************************************************************)
(* Implicit state machine: sync_logs task lifecycle + connector status      *)
(* mirror, as driven by the syncer worker/scheduler and the DAO CAS writes. *)
(*                                                                          *)
(* Code under model:                                                        *)
(*   internal/dao/sync_task.go                                              *)
(*     ClaimTask / RescheduleClaimed / RecoverRunning / FailTask /          *)
(*     HandleTransientFailure / CompleteSyncTask / CompletePruneTask /      *)
(*     createScheduledTask                                                  *)
(*   internal/syncer/task_worker.go (claim -> execute -> settle)            *)
(*   internal/syncer/scheduler.go   (scan gates on connector.status = "5")  *)
(*                                                                          *)
(* Task A is the task owned by one worker. Task B is a sibling SCHEDULE     *)
(* task (another KB of the same connector, or a user-triggered re-sync).    *)
(* conn is the connector.status mirror; the scheduler only discovers        *)
(* SCHEDULE tasks while conn = "Schedule".                                  *)
(*                                                                          *)
(* CONSTANTS select the design:                                             *)
(*   GuardedFail        - FailTask only fires on RUNNING (fix) vs any       *)
(*                        non-CANCEL status (current: status <> "2").       *)
(*   SettleByPendingWork - terminal connector settlement keeps the          *)
(*                        connector SCHEDULE while SCHEDULE tasks remain    *)
(*                        (fix) vs blindly mirroring DONE/FAIL (current).   *)
(***************************************************************************)
EXTENDS Naturals, TLC

CONSTANT GuardedFail, SettleByPendingWork
ASSUME GuardedFail \in BOOLEAN
ASSUME SettleByPendingWork \in BOOLEAN

TaskStatuses == {"Schedule", "Running", "Done", "Fail", "Cancel"}
ConnStatuses == {"Schedule", "Running", "Done", "Fail", "Cancel"}

VARIABLES a, b, conn
vars == <<a, b, conn>>

TypeOK ==
    /\ a \in TaskStatuses
    /\ b \in {"none"} \cup TaskStatuses
    /\ conn \in ConnStatuses

Init == a = "Schedule" /\ b = "none" /\ conn = "Schedule"

(* ClaimTask + MarkConnectorRunning. *)
ClaimA ==
    /\ a = "Schedule"
    /\ a' = "Running"
    /\ conn' = "Running"
    /\ b' = b

(* CompleteSyncTask / CompletePruneTask: task -> DONE, connector mirrors DONE,
   then createScheduledTask chains the next run. When a SCHEDULE task already
   exists the create branch is skipped (reuse), so the connector reset that
   only lives in the create branch never runs in the current design. *)
CompleteA ==
    /\ a = "Running"
    /\ a' = "Done"
    /\ IF b = "none"
       THEN /\ b' = "Schedule"
            /\ conn' = "Schedule"
       ELSE /\ b' = b
            /\ conn' = IF SettleByPendingWork THEN "Schedule" ELSE "Done"

(* Claim sibling B (another KB of the same connector). Both tasks may run at
   once because the connector lock is per connector+KB; the connector mirror
   is RUNNING while either one executes. *)
ClaimB ==
    /\ b = "Schedule"
    /\ b' = "Running"
    /\ conn' = "Running"
    /\ a' = a

(* CompleteB settles the sibling. The fixed settlement keeps the connector
   SCHEDULE while A is still pending or running; the current design mirrors
   DONE unconditionally. *)
CompleteB ==
    /\ b = "Running"
    /\ b' = "Done"
    /\ conn' = IF SettleByPendingWork /\ a \in {"Schedule", "Running"} THEN "Schedule" ELSE "Done"
    /\ a' = a

(* FailTask: worker could not load the task context after claiming. Current
   design guards only status <> CANCEL and (connectorID = "") never touches
   the connector mirror. Fixed design guards RUNNING, resolves the connector
   from the task row, and settles it by pending work. *)
FailA ==
    /\ IF GuardedFail THEN a = "Running" ELSE a # "Cancel"
    /\ a' = "Fail"
    /\ conn' = IF SettleByPendingWork
               THEN (IF b \in {"Schedule", "Running"} THEN "Schedule" ELSE "Fail")
               ELSE conn
    /\ b' = b

(* HandleTransientFailure with the retry budget exhausted: task -> FAIL and
   the connector blindly mirrors FAIL in the current design. The fixed
   settlement locks the connector row before it counts pending work, so the
   count and the write are atomic with respect to sibling completion (which
   takes the same lock); modelling them as one step is faithful to that. *)
ExhaustA ==
    /\ a = "Running"
    /\ a' = "Fail"
    /\ conn' = IF SettleByPendingWork /\ b \in {"Schedule", "Running"} THEN "Schedule" ELSE "Fail"
    /\ b' = b

(* HandleTransientFailure below budget: task back to SCHEDULE for retry. *)
RetryA ==
    /\ a = "Running"
    /\ a' = "Schedule"
    /\ conn' = "Schedule"
    /\ b' = b

(* RecoverRunning at syncer startup: RUNNING tasks return to SCHEDULE and the
   connector mirror is reset from any non-CANCEL status (the Go update uses
   "status <> Cancel"); a disabled connector keeps its CANCEL latch. *)
RecoverA ==
    /\ a = "Running"
    /\ a' = "Schedule"
    /\ conn' = IF conn # "Cancel" THEN "Schedule" ELSE conn
    /\ b' = b

(* User-triggered sync creates a sibling SCHEDULE task and resets the mirror
   (create branch of createScheduledTask / ScheduleConnectorTasks). *)
CreateB ==
    /\ b = "none"
    /\ b' = "Schedule"
    /\ conn' = "Schedule"
    /\ a' = a

(* Connector cancel: disables the connector and cancels every active log. *)
CancelConnector ==
    /\ conn # "Cancel"
    /\ conn' = "Cancel"
    /\ a' = IF a \in {"Schedule", "Running"} THEN "Cancel" ELSE a
    /\ b' = "none"

Next ==
    \/ ClaimA \/ CompleteA \/ FailA \/ ExhaustA \/ RetryA
    \/ ClaimB \/ CompleteB
    \/ RecoverA \/ CreateB \/ CancelConnector

Spec == Init /\ [][Next]_vars

(* Terminal task states are absorbing: no late writer may reopen or rewrite
   a settled run. Violated by the unguarded FailTask (DONE -> FAIL). *)
TerminalAbsorption == [][(a \in {"Done", "Fail", "Cancel"}) => (a' = a)]_vars

(* Liveness prerequisite of the scheduler scan: whenever neither task is
   running, any pending SCHEDULE task must be discoverable, i.e.
   conn = "Schedule". Violated by the reuse branch of createScheduledTask, by
   the FAIL mirror, and by FailTask leaving the connector RUNNING forever. *)
PendingWorkDiscoverable ==
    (a # "Running" /\ b # "Running" /\ (a = "Schedule" \/ b = "Schedule")) => conn = "Schedule"

(* A terminal task A must not leave the connector terminal while sibling B is
   still running: settlement counts RUNNING siblings as pending work, so the
   gate stays open if B reschedules itself. RUNNING is allowed because B may
   be claimed after A has already settled. *)
SettlementCountsRunningSiblings ==
    (b = "Running" /\ a \in {"Done", "Fail"}) => conn \in {"Schedule", "Running"}

=============================================================================
