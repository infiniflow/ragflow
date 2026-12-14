--------------------------- MODULE IngestionTaskCancel ---------------------------
(***************************************************************************)
(* Implicit state machine: ingestion task lifecycle + cancel signalling.    *)
(*                                                                          *)
(* Code under model:                                                        *)
(*   internal/service/ingestion_task_service.go                             *)
(*     stopActiveTask / RequestStop / MarkStopped / retryWithFreshRunIdentity*)
(*     TransitionTaskToRunning / markScheduledAfterPublish                  *)
(*   internal/ingestion/service/ingestion_service.go                        *)
(*     defaultCancelCheck / pollCancel / runTask / markStopped              *)
(*                                                                          *)
(* CONSTANT UseRedisFlag selects the cancel-signal design:                  *)
(*   TRUE  - current design: CAS RUNNING->STOPPING, then a separate Redis   *)
(*           SET {task}-cancel; the worker treats flag OR STOPPING as cancel.*)
(*   FALSE - fixed design: DB STOPPING is the single cancel signal.         *)
(*                                                                          *)
(* The Redis SET is modelled as an arbitrarily delayed step (pendingSet),   *)
(* because the Go code performs it after the CAS, outside any transaction.  *)
(***************************************************************************)
EXTENDS Naturals, TLC

CONSTANT UseRedisFlag, MaxGen
ASSUME UseRedisFlag \in BOOLEAN
ASSUME MaxGen \in Nat /\ MaxGen >= 1

Statuses == {"Created", "Scheduled", "Running", "Stopping", "Stopped", "Completed", "Failed"}
Terminal == {"Stopped", "Completed", "Failed"}

VARIABLES status, flag, pendingSet, gen, stopGen, worker
vars == <<status, flag, pendingSet, gen, stopGen, worker>>

TypeOK ==
    /\ status \in Statuses
    /\ flag \in BOOLEAN
    /\ pendingSet \in BOOLEAN
    /\ gen \in 1..MaxGen
    /\ stopGen \in 0..MaxGen
    /\ worker \in BOOLEAN

Init ==
    /\ status = "Created"
    /\ flag = FALSE
    /\ pendingSet = FALSE
    /\ gen = 1
    /\ stopGen = 0
    /\ worker = FALSE

(* markScheduledAfterPublish: CREATED -> SCHEDULED once NATS publish lands. *)
Publish ==
    /\ status = "Created"
    /\ status' = "Scheduled"
    /\ UNCHANGED <<flag, pendingSet, gen, stopGen, worker>>

(* TransitionTaskToRunning: worker claims a queued task. *)
Claim ==
    /\ status \in {"Created", "Scheduled"}
    /\ status' = "Running"
    /\ worker' = TRUE
    /\ UNCHANGED <<flag, pendingSet, gen, stopGen>>

(* completeTask: RUNNING -> COMPLETED. *)
Complete ==
    /\ status = "Running"
    /\ status' = "Completed"
    /\ worker' = FALSE
    /\ UNCHANGED <<flag, pendingSet, gen, stopGen>>

(* markFailed: RUNNING -> FAILED (timeout / panic / pipeline error). *)
Fail ==
    /\ status = "Running"
    /\ status' = "Failed"
    /\ worker' = FALSE
    /\ UNCHANGED <<flag, pendingSet, gen, stopGen>>

(* stopActiveTask: CREATED/SCHEDULED -> STOPPED, no worker involved. *)
StopQueued ==
    /\ status \in {"Created", "Scheduled"}
    /\ status' = "Stopped"
    /\ UNCHANGED <<flag, pendingSet, gen, stopGen, worker>>

(* stopActiveTask: CAS RUNNING -> STOPPING; the Redis SET (if any) is a
   separate step that may be delayed for an unbounded time. *)
StopRunningCAS ==
    /\ status = "Running"
    /\ status' = "Stopping"
    /\ stopGen' = gen
    /\ pendingSet' = UseRedisFlag
    /\ UNCHANGED <<flag, gen, worker>>

(* The in-flight Redis SET finally executes. *)
RedisSet ==
    /\ pendingSet
    /\ flag' = TRUE
    /\ pendingSet' = FALSE
    /\ UNCHANGED <<status, gen, stopGen, worker>>

(* pollCancel / defaultCancelCheck fires and markStopped settles the task.
   With UseRedisFlag the flag alone is authoritative; the fix requires the
   DB STOPPING status. markStopped deletes the flag best-effort. *)
DetectCancel ==
    /\ worker
    /\ (status = "Stopping" \/ (UseRedisFlag /\ flag))
    /\ status' = "Stopped"
    /\ worker' = FALSE
    /\ flag' = FALSE
    /\ UNCHANGED <<pendingSet, gen, stopGen>>

(* TransitionTaskToRunning STOPPING branch: MQ redelivery finalizes the stop
   without a worker and clears the flag. *)
RedeliveryStop ==
    /\ status = "Stopping"
    /\ status' = "Stopped"
    /\ flag' = FALSE
    /\ worker' = FALSE
    /\ UNCHANGED <<pendingSet, gen, stopGen>>

(* createAndEnqueueWithKBCache FAILED/STOPPED branch: retry opens a new run
   generation and clears any leftover cancel flag after the identity commits. *)
Retry ==
    /\ status \in {"Stopped", "Failed"}
    /\ gen < MaxGen
    /\ status' = "Created"
    /\ gen' = gen + 1
    /\ flag' = FALSE
    /\ worker' = FALSE
    /\ UNCHANGED <<pendingSet, stopGen>>

Next ==
    \/ Publish \/ Claim \/ Complete \/ Fail \/ StopQueued
    \/ StopRunningCAS \/ RedisSet \/ DetectCancel \/ RedeliveryStop \/ Retry

Spec == Init /\ [][Next]_vars
LiveSpec == Spec /\ WF_vars(DetectCancel) /\ WF_vars(RedeliveryStop)

(* A running worker of a NEWER run generation must never observe a cancel
   signal issued for an older generation. stopGen # gen means the last stop
   targeted a previous run; flag is the only signal that can survive into a
   new generation because its write is detached from the CAS. *)
NoSpuriousCancel ==
    ~(worker /\ status = "Running" /\ UseRedisFlag /\ flag /\ stopGen # gen)

(* Every accepted stop of a running task eventually settles terminally. *)
StopSettles == (status = "Stopping") ~> (status \in Terminal)

=============================================================================
