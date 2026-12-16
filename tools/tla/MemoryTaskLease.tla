----------------------------- MODULE MemoryTaskLease -----------------------------
(***************************************************************************)
(* Implicit state machine: durable memory-extraction checkpoints + leases.  *)
(*                                                                          *)
(* Code under model: internal/dao/memory_task.go                            *)
(*   Claim / RenewLease / PersistExtraction / PersistStore / ScheduleRetry / *)
(*   MarkFailed / MarkUnclaimedFailed / Complete                            *)
(*                                                                          *)
(* Every checkpoint write is a CAS guarded by (state, lease_owner,          *)
(* lease_expires_at > now). This model verifies that design: two workers,   *)
(* arbitrary lease expiry and retry-due ticks. Expected result: PASS.       *)
(*                                                                          *)
(* LeasedWritesOnly covers writes into Extracted/Stored/Completed. It does  *)
(* not cover MarkUnclaimedFailed (Pending -> Failed when raw-message         *)
(* storage fails), which intentionally writes without a lease; that         *)
(* transition is modelled but excluded from the property's target states.   *)
(*                                                                          *)
(* MaxAttempt bounds how many claims TLC explores; the DAO has no attempt   *)
(* limit, so the PASS result covers at most MaxAttempt claims.              *)
(***************************************************************************)
EXTENDS Naturals, TLC

CONSTANT MaxAttempt
ASSUME MaxAttempt \in Nat /\ MaxAttempt >= 1

Workers == {"w1", "w2"}
Active == {"Pending", "Extracted", "Stored"}
AllStates == Active \cup {"Completed", "Failed"}

VARIABLES state, owner, live, due, attempt, writer
vars == <<state, owner, live, due, attempt, writer>>

(* `writer` records which worker issued the current checkpoint write; it is
   auxiliary state read by LeasedWritesOnly to check the writer against the
   pre-write owner. *)
TypeOK ==
    /\ state \in AllStates
    /\ owner \in Workers \cup {""}
    /\ live \in BOOLEAN
    /\ due \in BOOLEAN
    /\ attempt \in 0..MaxAttempt
    /\ writer \in Workers \cup {""}

Init ==
    /\ state = "Pending"
    /\ owner = ""
    /\ live = FALSE
    /\ due = TRUE
    /\ attempt = 0
    /\ writer = ""

(* Claim: active state, no live lease, retry due; increments attempts. *)
Claim(w) ==
    /\ state \in Active
    /\ ~live
    /\ due
    /\ attempt < MaxAttempt
    /\ owner' = w
    /\ live' = TRUE
    /\ due' = FALSE
    /\ attempt' = attempt + 1
    /\ state' = state
    /\ writer' = writer

(* Lease expiry tick. The owner string remains, exactly as in the row. *)
Expire ==
    /\ live
    /\ live' = FALSE
    /\ UNCHANGED <<state, owner, due, attempt, writer>>

(* next_retry_at elapses while no live lease is held. *)
RetryDue ==
    /\ ~due
    /\ ~live
    /\ due' = TRUE
    /\ UNCHANGED <<state, owner, live, attempt, writer>>

(* PersistExtraction: PENDING -> EXTRACTED under a live owned lease. *)
Extract(w) ==
    /\ state = "Pending"
    /\ owner = w
    /\ live
    /\ state' = "Extracted"
    /\ writer' = w
    /\ UNCHANGED <<owner, live, due, attempt>>

(* PersistStore: EXTRACTED -> STORED under a live owned lease. *)
Store(w) ==
    /\ state = "Extracted"
    /\ owner = w
    /\ live
    /\ state' = "Stored"
    /\ writer' = w
    /\ UNCHANGED <<owner, live, due, attempt>>

(* Complete: STORED -> COMPLETED, lease released. *)
Complete(w) ==
    /\ state = "Stored"
    /\ owner = w
    /\ live
    /\ state' = "Completed"
    /\ owner' = ""
    /\ live' = FALSE
    /\ writer' = w
    /\ UNCHANGED <<due, attempt>>

(* MarkFailed: any active state -> FAILED under a live owned lease. *)
Fail(w) ==
    /\ state \in Active
    /\ owner = w
    /\ live
    /\ state' = "Failed"
    /\ owner' = ""
    /\ live' = FALSE
    /\ writer' = w
    /\ UNCHANGED <<due, attempt>>

(* MarkUnclaimedFailed: an unowned Pending task fails before any claim. *)
MarkUnclaimedFailed ==
    /\ state = "Pending"
    /\ owner = ""
    /\ ~live
    /\ state' = "Failed"
    /\ writer' = ""
    /\ UNCHANGED <<owner, live, due, attempt>>

(* ScheduleRetry: release the lease, keep the checkpoint, defer the next due. *)
ScheduleRetry(w) ==
    /\ state \in Active
    /\ owner = w
    /\ live
    /\ live' = FALSE
    /\ owner' = ""
    /\ due' = FALSE
    /\ UNCHANGED <<state, attempt, writer>>

Next ==
    \/ \E w \in Workers: Claim(w) \/ Extract(w) \/ Store(w) \/ Complete(w) \/ Fail(w) \/ ScheduleRetry(w)
    \/ MarkUnclaimedFailed
    \/ Expire \/ RetryDue

Spec == Init /\ [][Next]_vars

(* Terminal checkpoints are absorbing. *)
TerminalAbsorption == [][(state \in {"Completed", "Failed"}) => (state' = state)]_vars

(* Checkpoints only move forward along the durable pipeline. *)
MonotonicCheckpoint ==
    [][(state' # state) =>
        \/ (state = "Pending" /\ state' = "Extracted")
        \/ (state = "Extracted" /\ state' = "Stored")
        \/ (state = "Stored" /\ state' = "Completed")
        \/ (state \in Active /\ state' = "Failed")]_vars

(* No checkpoint write ever lands without a live lease, and the writer must be
   the pre-write owner: a stale worker whose lease was reclaimed cannot land
   a checkpoint under the new owner. MarkUnclaimedFailed is excluded by the
   target-state set (see the module comment). *)
LeasedWritesOnly ==
    [][(state' \in {"Extracted", "Stored", "Completed"} /\ state' # state) =>
        (live /\ owner # "" /\ writer' = owner)]_vars

=============================================================================
