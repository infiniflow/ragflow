---------------------------- MODULE SyncResumeDisable ----------------------------
(***************************************************************************)
(* Implicit state machine: connector enablement (CANCEL = disabled) vs the  *)
(* user "resume failed sync task" command, plus the claim mirror.           *)
(*                                                                          *)
(* Code under model:                                                        *)
(*   internal/service/connector.go                                          *)
(*     cancelConnectorTasks - locks the connector's failed rows, then       *)
(*                            CancelRunningOrScheduledLogs + connector      *)
(*                            status := CANCEL (disable)                    *)
(*     ResumeFailedSync - permission + checkpoint checks only; never        *)
(*                            reads connector status                        *)
(*   internal/dao/connector.go                                              *)
(*     ResumeFailedSyncTask - locks the task row, then the connector,       *)
(*                            refuses CANCEL, then FAIL -> SCHEDULE and     *)
(*                            connector := SCHEDULE                         *)
(*   internal/dao/sync_task.go                                              *)
(*     MarkConnectorRunning - connector := RUNNING unless CANCEL            *)
(*   internal/syncer/scheduler.go - discovery gates on connector.status="5" *)
(*   internal/syncer/task_worker.go - no connector-enablement recheck       *)
(*                                                                          *)
(* `disabled` is a latch set by the explicit disable command and cleared    *)
(* only by an explicit enable command. Resuming one failed task must not    *)
(* silently re-enable a disabled connector.                                 *)
(*                                                                          *)
(* CONSTANTS select the design:                                             *)
(*   GuardedResume - FALSE (current): resume mirrors SCHEDULE onto the      *)
(*                   connector regardless of its enablement.                *)
(*                   TRUE (fix): resume refuses a CANCEL (disabled)         *)
(*                   connector inside the row-lock transaction.             *)
(*   GuardedMirror - FALSE (current): the claim mirror writes RUNNING       *)
(*                   unconditionally.                                       *)
(*                   TRUE (fix): the mirror skips a CANCEL connector.       *)
(*   AtomicDisable - FALSE (current): log cancellation and the connector    *)
(*                   CANCEL latch are two statements, so a resume can land  *)
(*                   between them.                                          *)
(*                   TRUE (fix): the failed rows are locked before the      *)
(*                   cancel, so a resume either commits first (and its      *)
(*                   SCHEDULE row is then cancelled) or waits and is        *)
(*                   refused by the CANCEL latch.                           *)
(***************************************************************************)
EXTENDS Naturals, TLC

CONSTANTS GuardedResume, GuardedMirror, AtomicDisable
ASSUME /\ GuardedResume \in BOOLEAN
       /\ GuardedMirror \in BOOLEAN
       /\ AtomicDisable \in BOOLEAN

ConnStatuses == {"Schedule", "Running", "Done", "Fail", "Cancel"}
TaskStatuses == {"Fail", "Schedule", "Running", "Done", "Cancel"}

VARIABLES conn, task, disabled, logsCancelled, claimPending
vars == <<conn, task, disabled, logsCancelled, claimPending>>

TypeOK ==
    /\ conn \in ConnStatuses
    /\ task \in TaskStatuses
    /\ disabled \in BOOLEAN
    /\ logsCancelled \in BOOLEAN
    /\ claimPending \in BOOLEAN

Init ==
    /\ conn \in {"Cancel", "Done"}
    /\ task = "Fail"
    /\ disabled = (conn = "Cancel")
    /\ logsCancelled = FALSE
    /\ claimPending = FALSE

(* Fixed disable: cancel active logs and latch CANCEL under one connector
   lock, so no resume or claim mirror can interleave. *)
DisableAtomic ==
    /\ AtomicDisable
    /\ conn' = "Cancel"
    /\ task' = IF task \in {"Schedule", "Running"} THEN "Cancel" ELSE task
    /\ disabled' = TRUE
    /\ logsCancelled' = FALSE
    /\ UNCHANGED claimPending

(* Current disable, first statement: active logs cancelled, connector not
   latched yet. A failed task is left untouched. *)
CancelLogs ==
    /\ ~AtomicDisable
    /\ logsCancelled = FALSE
    /\ task' = IF task \in {"Schedule", "Running"} THEN "Cancel" ELSE task
    /\ logsCancelled' = TRUE
    /\ UNCHANGED <<conn, disabled, claimPending>>

(* Current disable, second statement: the connector latch. *)
DisableConn ==
    /\ ~AtomicDisable
    /\ logsCancelled = TRUE
    /\ conn' = "Cancel"
    /\ disabled' = TRUE
    /\ logsCancelled' = FALSE
    /\ UNCHANGED <<task, claimPending>>

(* Explicit user re-enable (ScheduleConnectorTasks on an enabled connector). *)
Enable ==
    /\ conn = "Cancel"
    /\ conn' = "Schedule"
    /\ disabled' = FALSE
    /\ UNCHANGED <<task, logsCancelled, claimPending>>

(* ResumeFailedSyncTask: FAIL -> SCHEDULE + connector mirror. Current design
   writes the mirror unconditionally; the fix refuses a disabled connector. *)
Resume ==
    /\ task = "Fail"
    /\ IF GuardedResume THEN conn # "Cancel" ELSE TRUE
    /\ task' = "Schedule"
    /\ conn' = "Schedule"
    /\ UNCHANGED <<disabled, logsCancelled, claimPending>>

(* ClaimTask: the task row is claimed before the connector mirror. *)
ClaimTask ==
    /\ task = "Schedule"
    /\ conn = "Schedule"
    /\ claimPending = FALSE
    /\ task' = "Running"
    /\ claimPending' = TRUE
    /\ UNCHANGED <<conn, disabled, logsCancelled>>

(* MarkConnectorRunning: the mirror. Current design writes it without a status
   condition; the fix skips a connector that disable latched to CANCEL. A
   skipped mirror still finishes the claim: the update matches no row and
   returns no error, so claimPending is cleared and the connector keeps its
   status. *)
MirrorRunning ==
    /\ claimPending = TRUE
    /\ conn' = IF GuardedMirror /\ conn = "Cancel" THEN conn ELSE "Running"
    /\ claimPending' = FALSE
    /\ UNCHANGED <<task, disabled, logsCancelled>>

(* CompleteSyncTask settlement (no sibling work). *)
Complete ==
    /\ task = "Running"
    /\ claimPending = FALSE
    /\ task' = "Done"
    /\ conn' = "Done"
    /\ UNCHANGED <<disabled, logsCancelled, claimPending>>

Next ==
    \/ DisableAtomic
    \/ CancelLogs
    \/ DisableConn
    \/ Enable
    \/ Resume
    \/ ClaimTask
    \/ MirrorRunning
    \/ Complete

(* A disabled connector stays disabled until an explicit enable: no task
   command may quietly reopen the discovery gate. *)
DisableAbsorption == disabled = TRUE => conn = "Cancel"

(* A disabled connector never runs work. *)
DisabledNotRunning == conn = "Cancel" => task \notin {"Schedule", "Running"}

Spec == Init /\ [][Next]_vars

=============================================================================
