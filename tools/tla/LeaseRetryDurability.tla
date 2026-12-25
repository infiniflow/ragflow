---------------------------- MODULE LeaseRetryDurability ----------------------------
(*******************************************************************************)
(* Abstracts the retry for a task seen under another worker's live claim lease. *)
(*                                                                               *)
(* Code under model:                                                             *)
(*   internal/syncer/task_worker.go - scheduleLeaseRetry registers an in-memory  *)
(*     Scheduler.ScheduleTaskAfter timer and then acks the NATS delivery.        *)
(*   internal/dao/sync_task.go - RecoverRunning is called only by the scheduler  *)
(*     startup scan, and it skips rows whose claim lease is still live.         *)
(*                                                                               *)
(* With the current design (DurableRetry = FALSE), the process can exit after   *)
(* the Ack. The in-memory retry is gone; no later periodic path reclaims the    *)
(* expired lease, so the row stays RUNNING until some process starts after      *)
(* expiry. The fixed design (DurableRetry = TRUE) models a persisted retry      *)
(* that a restarted process can act on.                                        *)
(*******************************************************************************)
EXTENDS Naturals, TLC

CONSTANTS DurableRetry, PeriodReclaim
ASSUME /\ DurableRetry \in BOOLEAN
       /\ PeriodReclaim \in BOOLEAN

VARIABLES state, leaseLive, timer, acked, running, reclaimed

vars == <<state, leaseLive, timer, acked, running, reclaimed>>

TypeOK ==
    /\ state \in {"Running", "Due", "Recovered", "Stuck"}
    /\ leaseLive \in BOOLEAN
    /\ timer \in BOOLEAN
    /\ acked \in BOOLEAN
    /\ running \in BOOLEAN
    /\ reclaimed \in BOOLEAN

Init ==
    /\ state = "Running"
    /\ leaseLive = TRUE
    /\ timer = FALSE
    /\ acked = FALSE
    /\ running = TRUE
    /\ reclaimed = FALSE

(* Another worker sees the live lease and schedules a delayed retry. *)
ObserveLive ==
    /\ state = "Running"
    /\ leaseLive = TRUE
    /\ timer' = TRUE
    /\ UNCHANGED <<state, leaseLive, acked, running, reclaimed>>

(* The worker acks the delivery after scheduling the retry, in both designs.
   Durability is independent of acknowledgement and is captured by Exit. *)
Ack ==
    /\ state = "Running"
    /\ timer = TRUE
    /\ acked' = TRUE
    /\ state' = "Due"
    /\ UNCHANGED <<leaseLive, timer, running, reclaimed>>

(* Owner process exits. The in-memory retry is lost; a persisted one remains. *)
Exit ==
    /\ running
    /\ running' = FALSE
    /\ IF DurableRetry THEN UNCHANGED timer ELSE timer' = FALSE
    /\ UNCHANGED <<state, leaseLive, acked, reclaimed>>

LeaseExpire ==
    /\ leaseLive
    /\ leaseLive' = FALSE
    /\ UNCHANGED <<state, timer, acked, running, reclaimed>>

(* Startup recovery after a restart, or a new periodic reclaim, acts on an
   expired lease when a retry trigger remains (or a periodic scan exists). *)
Recover ==
    /\ ~leaseLive
    /\ (timer \/ PeriodReclaim \/ ~running)
    /\ state' = "Recovered"
    /\ reclaimed' = TRUE
    /\ UNCHANGED <<leaseLive, timer, acked, running>>

(* An expired lease with no retry trigger and no periodic scan is stranded.
   Only unrecovered work can become stuck. *)
MarkStuck ==
    /\ state \in {"Running", "Due"}
    /\ ~leaseLive
    /\ acked
    /\ ~timer
    /\ ~PeriodReclaim
    /\ ~reclaimed
    /\ state' = "Stuck"
    /\ UNCHANGED <<leaseLive, timer, acked, running, reclaimed>>

Next ==
    \/ ObserveLive
    \/ Ack
    \/ Exit
    \/ LeaseExpire
    \/ Recover
    \/ MarkStuck

(* An expired lease is stranded only if there is no retry trigger and no scan.
   The predicate deliberately does not mention DurableRetry: if Exit ever drops
   the durable timer again, MarkStuck becomes reachable and this fails. *)
NoStuckLease == state # "Stuck"

Spec == Init /\ [][Next]_vars
=============================================================================
