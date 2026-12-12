---------------------------- MODULE SyncRecoverRunning ----------------------------
(***************************************************************************)
(* Implicit state machine: sync_logs RUNNING-row recovery vs live workers.  *)
(*                                                                          *)
(* Code under model:                                                        *)
(*   internal/dao/sync_task.go                                              *)
(*     ClaimTask      - CAS SCHEDULE -> RUNNING (FOR UPDATE)                *)
(*     RecoverRunning - startup reset of ALL RUNNING rows to SCHEDULE       *)
(*     CompleteSyncTask / CompletePruneTask - completion write guarded      *)
(*                        only by status = RUNNING (no claim identity)      *)
(*   internal/syncer/scheduler.go  publishStartupTasks -> RecoverRunning    *)
(*   internal/syncer/task_worker.go claim -> execute -> settle              *)
(*   internal/engine/nats/syncer.go DeliverGroup RAGFLOW_SYNCER_WORKERS     *)
(*                        (queue group: multiple syncer instances compete)  *)
(*                                                                          *)
(* One task row, two worker instances. `live` is the set of [worker, gen]   *)
(* executions still running; `gen` is the claim generation of the row.      *)
(* RecoverRunning runs at ANY instance startup and resets the row without   *)
(* stopping the execution that owns it.                                     *)
(*                                                                          *)
(* CONSTANT selects the design:                                             *)
(*   LeaseGated - FALSE (current): RecoverRunning resets every RUNNING row. *)
(*                TRUE (fix): the claim carries a DB lease refreshed by a   *)
(*                heartbeat; recovery only resets rows whose lease expired. *)
(*                Expiry is a deadline, not proof of death: a delayed        *)
(*                heartbeat can lapse under a live execution. The fix       *)
(*                The fix also guards settlement writes by claim identity,  *)
(*                so a stale execution can never finalize a newer claim.    *)
(***************************************************************************)
EXTENDS Naturals, TLC, FiniteSets

CONSTANT LeaseGated
ASSUME LeaseGated \in BOOLEAN

Workers == {"w1", "w2"}
MaxGen == 2
Gens == 0..MaxGen

VARIABLES row, gen, live, lease, landed
vars == <<row, gen, live, lease, landed>>

TypeOK ==
    /\ row \in {"Schedule", "Running", "Done"}
    /\ gen \in Gens
    /\ live \subseteq (Workers \X Gens)
    /\ lease \in BOOLEAN
    /\ landed \in Gens

Init ==
    /\ row = "Schedule"
    /\ gen = 0
    /\ live = {}
    /\ lease = FALSE
    /\ landed = 0

(* ClaimTask: CAS SCHEDULE -> RUNNING. The fixed design stamps a lease on
   the row in the same transaction; the current design has no lease column
   (the flag is then simply never consulted). *)
Claim(w) ==
    /\ row = "Schedule"
    /\ gen < MaxGen
    /\ row' = "Running"
    /\ gen' = gen + 1
    /\ live' = live \union {<<w, gen + 1>>}
    /\ lease' = TRUE
    /\ landed' = landed

(* CompleteSyncTask / CompletePruneTask: the completion write lands whenever
   the row is RUNNING. Current design: no claim identity, so an old execution
   can finalize a newer claim. Fixed design: the write also requires the
   claim generation to match (claim_token guard). Otherwise it is dropped. *)
Complete(w, g) ==
    /\ <<w, g>> \in live
    /\ live' = live \ {<<w, g>>}
    /\ IF row = "Running" /\ (IF LeaseGated THEN g = gen ELSE TRUE)
       THEN /\ row' = "Done"
            /\ landed' = g
            /\ lease' = FALSE
       ELSE /\ row' = row
            /\ landed' = landed
            /\ lease' = lease
    /\ gen' = gen

(* Worker crash: the execution dies without settling the row. *)
Crash(w, g) ==
    /\ <<w, g>> \in live
    /\ live' = live \ {<<w, g>>}
    /\ row' = row
    /\ gen' = gen
    /\ lease' = lease
    /\ landed' = landed

(* Lease TTL expiry. The lease is a wall-clock deadline: a stalled heartbeat
   or a paused process can let it lapse while the claiming execution is still
   alive. Expiry therefore does not prove the worker stopped, and this model
   does not assume it does. *)
LeaseExpire ==
    /\ lease = TRUE
    /\ lease' = FALSE
    /\ UNCHANGED <<row, gen, live, landed>>

(* A worker whose lease was reclaimed detects the loss on its next heartbeat
   and abandons the row without settling it. This is a separate transition:
   token-guarded settlement drops the stale write, it does not stop the
   execution. *)
Abandon(w, g) ==
    /\ <<w, g>> \in live
    /\ live' = live \ {<<w, g>>}
    /\ UNCHANGED <<row, gen, lease, landed>>

(* RecoverRunning at another instance's startup. Current design: reset every
   RUNNING row unconditionally. Fixed design: only rows with no live lease.
   Neither variant stops the execution that owns the row. *)
Recover ==
    /\ row = "Running"
    /\ IF LeaseGated THEN lease = FALSE ELSE TRUE
    /\ row' = "Schedule"
    /\ gen' = gen
    /\ live' = live
    /\ lease' = lease
    /\ landed' = landed

Next ==
    \/ \E w \in Workers : Claim(w)
    \/ \E w \in Workers, g \in Gens : Complete(w, g)
    \/ \E w \in Workers, g \in Gens : Crash(w, g)
    \/ \E w \in Workers, g \in Gens : Abandon(w, g)
    \/ LeaseExpire
    \/ Recover

(* A rescheduled row has no live execution. This holds when lease expiry
   implies the execution stopped (timely heartbeats or a crash). A delayed
   heartbeat can expire the lease under a live execution, so the lease-gated
   design does NOT guarantee this invariant; the stale execution is only
   prevented from settling (NoStaleLanding). *)
ScheduledNotLive == row = "Schedule" => live = {}

(* At most one execution of the task may run at any time. *)
NoOverlap == Cardinality(live) <= 1

(* A landed completion must not belong to an older generation than a still
   live execution: an old run must not finalize (and thereby strand) a newer
   claim. *)
NoStaleLanding == landed # 0 => \A e \in live : e[2] <= landed

Spec == Init /\ [][Next]_vars

=============================================================================
