---------------------------- MODULE SyncResumeDisable ----------------------------
(***************************************************************************)
(* Implicit state machine: connector enablement (CANCEL = disabled) vs the  *)
(* user "resume failed sync task" command.                                  *)
(*                                                                          *)
(* Code under model:                                                        *)
(*   internal/service/connector.go                                          *)
(*     cancelConnectorTasks - CancelRunningOrScheduledLogs + connector      *)
(*                            status := CANCEL (disable)                    *)
(*     ResumeFailedSync     - permission + checkpoint checks only; never    *)
(*                            reads connector status                        *)
(*   internal/dao/connector.go                                              *)
(*     ResumeFailedSyncTask - FAIL -> SCHEDULE under FOR UPDATE, then       *)
(*                            connector status := SCHEDULE unconditionally  *)
(*   internal/syncer/scheduler.go - discovery gates on connector.status="5" *)
(*   internal/syncer/task_worker.go - no connector-enablement recheck       *)
(*                                                                          *)
(* `disabled` is a latch set by the explicit disable command and cleared    *)
(* only by an explicit enable command. Resuming one failed task must not    *)
(* silently re-enable a disabled connector.                                 *)
(*                                                                          *)
(* CONSTANT selects the design:                                             *)
(*   GuardedResume - FALSE (current): resume mirrors SCHEDULE onto the      *)
(*                   connector regardless of its enablement.                *)
(*                   TRUE (fix): resume refuses a CANCEL (disabled)         *)
(*                   connector inside the row-lock transaction.             *)
(***************************************************************************)
EXTENDS Naturals, TLC

CONSTANT GuardedResume
ASSUME GuardedResume \in BOOLEAN

ConnStatuses == {"Schedule", "Running", "Done", "Fail", "Cancel"}
TaskStatuses == {"Fail", "Schedule", "Running", "Done", "Cancel"}

VARIABLES conn, task, disabled
vars == <<conn, task, disabled>>

TypeOK ==
    /\ conn \in ConnStatuses
    /\ task \in TaskStatuses
    /\ disabled \in BOOLEAN

Init ==
    /\ conn \in {"Cancel", "Done"}
    /\ task = "Fail"
    /\ disabled = (conn = "Cancel")

(* cancelConnectorTasks: active logs cancelled, connector disabled. *)
Disable ==
    /\ conn' = "Cancel"
    /\ task' = IF task \in {"Schedule", "Running"} THEN "Cancel" ELSE task
    /\ disabled' = TRUE

(* Explicit user re-enable (ScheduleConnectorTasks on an enabled connector). *)
Enable ==
    /\ conn = "Cancel"
    /\ conn' = "Schedule"
    /\ disabled' = FALSE
    /\ task' = task

(* ResumeFailedSyncTask: FAIL -> SCHEDULE + connector mirror. Current design
   writes the mirror unconditionally; the fix refuses a disabled connector. *)
Resume ==
    /\ task = "Fail"
    /\ IF GuardedResume THEN conn # "Cancel" ELSE TRUE
    /\ task' = "Schedule"
    /\ conn' = "Schedule"
    /\ disabled' = disabled

(* Scheduler discovery + ClaimTask: only while the connector gate is open. *)
Claim ==
    /\ task = "Schedule"
    /\ conn = "Schedule"
    /\ task' = "Running"
    /\ conn' = "Running"
    /\ disabled' = disabled

(* CompleteSyncTask settlement (no sibling work). *)
Complete ==
    /\ task = "Running"
    /\ task' = "Done"
    /\ conn' = "Done"
    /\ disabled' = disabled

Next == Disable \/ Enable \/ Resume \/ Claim \/ Complete

(* A disabled connector stays disabled until an explicit enable: no task
   command may quietly reopen the discovery gate. *)
DisableAbsorption == disabled = TRUE => conn = "Cancel"

(* A disabled connector never runs work. *)
DisabledNotRunning == conn = "Cancel" => task \notin {"Schedule", "Running"}

Spec == Init /\ [][Next]_vars

=============================================================================
