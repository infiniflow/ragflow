# TLA+ models of RAGFlow's implicit state machines

This directory holds [TLA+](https://lamport.azurewebsites.net/tla/tla.html)
specifications (Leslie Lamport, Turing Award 2013) for the implicit state
machines that drive RAGFlow's task lifecycles, plus the TLC model-checker
configurations used to exhaustively explore their interleavings.

## Running

```bash
cd tools/tla
# current-design models (expected: counterexamples)
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup IngestionTaskCancel.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup SyncTaskLifecycle.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config SyncTaskLifecycleAbsorption.cfg SyncTaskLifecycle.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config SyncTaskLifecycleDiscoverability.cfg SyncTaskLifecycle.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config SyncRecoverRunning.cfg SyncRecoverRunning.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config AgentCancelContext.cfg AgentCancelContext.tla
# fixed-design models (expected: PASS)
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config IngestionTaskCancelFixed.cfg IngestionTaskCancel.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config SyncTaskLifecycleFixed.cfg SyncTaskLifecycle.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config SyncRecoverRunningFixed.cfg SyncRecoverRunning.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config AgentCancelContextFixed.cfg AgentCancelContext.tla
# verified designs (expected: PASS)
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup MemoryTaskLease.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config AgentSessionCancel.cfg AgentSessionCancel.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config KnowledgeCompileFenceLifecycle.cfg KnowledgeCompileFence.tla
# known gaps (expected: counterexamples, documented)
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config SyncRecoverRunningDelayed.cfg SyncRecoverRunning.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config KnowledgeCompileFence.cfg KnowledgeCompileFence.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config KnowledgeCompileFenceExpired.cfg KnowledgeCompileFence.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config LeaseRetryDurability.cfg LeaseRetryDurability.tla
# fixed designs for known gaps (expected: PASS)
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config LeaseRetryDurabilityFixed.cfg LeaseRetryDurability.tla
# unfenced / detached-flag variants (expected: counterexamples)
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config KnowledgeCompileFenceUnfenced.cfg KnowledgeCompileFence.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config AgentSessionCancelDetached.cfg AgentSessionCancel.tla
```

`tla2tools.jar` is the official TLC distribution (v1.8.0 release jar), not
checked in; fetch it with:

```bash
curl -sL -o tla2tools.jar https://github.com/tlaplus/tlaplus/releases/download/v1.8.0/tla2tools.jar
```

## Inventory of implicit state machines

Machines found by walking every status enum and every guarded status write in
the Go tree. "Modelled" links the spec that covers the machine; the rest are
inventory entries whose guards were inspected during the same review.

| # | Machine | States | Code | Modelled |
|---|---------|--------|------|----------|
| 1 | Ingestion task lifecycle | CREATED / SCHEDULED / RUNNING / STOPPING / STOPPED / COMPLETED / FAILED | `internal/service/ingestion_task_service.go`, `internal/common/constants.go`, worker `internal/ingestion/service/ingestion_service.go` | `IngestionTaskCancel.tla` |
| 2 | Pipeline run ledger | UNSTART → SCHEDULE → RUNNING → DONE / FAIL / CANCEL (monotonic, from-state guarded) | `internal/dao/pipeline_operation_log.go` (`AdvanceOpenLog`, `CreateOpenLog`, `NextRunCount`) | ledger writes are guarded by from-states; covered indirectly by machine 1's terminal settlement |
| 3 | Document run projection | UNSTART / RUNNING / DONE / FAIL / CANCEL derived from the latest task | `internal/ingestion/service/ingestion_service.go` (`docRunFromTasks`), `internal/service/document/document_ingest.go` | derived projection, no independent transitions |
| 4 | Sync task lifecycle | SCHEDULE "5" / RUNNING "1" / CANCEL "2" / DONE "3" / FAIL "4" | `internal/dao/sync_task.go` (`ClaimTask`, `RescheduleClaimed`, `RecoverRunning`, `FailTask`, `HandleTransientFailure`, `CompleteSyncTask`, `CompletePruneTask`), `internal/syncer/task_worker.go` | `SyncTaskLifecycle.tla`, `SyncRecoverRunning.tla` |
| 5 | Connector status mirror | same enum as 4; doubles as enablement flag (CANCEL = disabled) and scheduler discovery gate (`connector.status = "5"`) | `internal/dao/sync_task.go`, `internal/dao/connector.go`, `internal/syncer/scheduler.go` | `SyncTaskLifecycle.tla` (`conn` variable) |
| 6 | Connector/KB lock lease | local map + Redis distributed lock, 24h TTL; execution deadline = earlier of the connector timeout and lease expiry − 5s | `internal/syncer/connector_lock.go`, `internal/syncer/task_coordinator.go` | lease-bounded execution inspected; no renewal path exists, deadline clamp keeps runs inside the lease. A crashed holder keeps the lock until the 24h TTL, and a reclaimed task retries every 3s until then — verified lock handoff or fenced writes are not implemented |
| 7 | Sync checkpoint store | load / save / delete per task, mutex-guarded clones | `internal/syncer/checkpoint_store.go` | single-writer store, no transitions |
| 8 | Memory extraction lease machine | Pending → Extracted → Stored → Completed / Failed, with `lease_owner`, `lease_expires_at`, `next_retry_at` | `internal/dao/memory_task.go`, `internal/service/memory_extractor.go` | `MemoryTaskLease.tla` |
| 9 | Agent cancel context | stRunning / stCancelling / stDone / stCancelHandled + interruptSent + timeout escalation + recursive parent/child propagation | `internal/harness/core/cancel.go` | `AgentCancelContext.tla` |
| 10 | Agent interrupt / resume | interrupt signal + checkpoint resume (loop/parallel) | `internal/harness/core/interrupt.go`, `internal/agent/workflowx/loop.go`, `internal/agent/workflowx/parallel.go` | resume guarded by `ErrLoopResumeStateInvalid`; inspected, not modelled |
| 11 | Agent session cancel/wait | `{sessionID}-cancel` Redis key + active-run tracker | `internal/agent/canvas/run_tracker.go` (token-guarded register/cancel/release Lua), `internal/service/agent.go` | `AgentSessionCancel.tla` |
| 12 | Knowledge-compile scheduling | idle / pending / running / completed + backlog/inflight claim leases | `internal/ingestion/knowledge_compile/scheduler.go` (claim/ack/touch/reclaim/cancel), `consumer.go` (heartbeat, `withWriteLock`, rebuild barrier) | `KnowledgeCompileFence.tla` |
| 13 | DB migration version gates | version constants gate startup steps | `internal/dao/migration.go` | sequential startup, no concurrency |
| 14 | MCP server session | session lifecycle over HTTP | `internal/handler/mcp_server.go` | inspected, not modelled |

## Counterexamples found and fixed

Upstream issues: [#23266](https://github.com/infiniflow/ragflow/issues/23266)
(ingestion cancel race),
[#23267](https://github.com/infiniflow/ragflow/issues/23267)
(sync terminal absorption),
[#23268](https://github.com/infiniflow/ragflow/issues/23268)
(connector discoverability),
[#23287](https://github.com/infiniflow/ragflow/issues/23287)
(startup recovery stomping live workers), and
[#23294](https://github.com/infiniflow/ragflow/issues/23294)
(task resume re-enabling a disabled connector; model
`SyncResumeDisable.tla` ships with its fix PR
[#23297](https://github.com/infiniflow/ragflow/pull/23297), based on main).

Fix PRs: [#23281](https://github.com/infiniflow/ragflow/pull/23281)
(ingestion), [#23282](https://github.com/infiniflow/ragflow/pull/23282)
(FailTask guard), [#23285](https://github.com/infiniflow/ragflow/pull/23285)
(connector discoverability, carries this toolkit), and
[#23291](https://github.com/infiniflow/ragflow/pull/23291)
(recover-lease for #23287, stacked on #23285).

### 1. Ingestion cancel flag race (`IngestionTaskCancel.tla`, `NoSpuriousCancel`)

TLC trace (7 states): `Claim → StopRunningCAS → DetectCancel → Retry → RedisSet → Claim`.
`stopActiveTask` performed the RUNNING → STOPPING CAS and then a *separate*
Redis `SET {task}-cancel`. The worker could observe STOPPING through the DB
fallback, finalize the stop, and the user could retry — all before the delayed
`SET` landed. The flag then cancelled the **new** run at the worker's pre-start
check or on its next 500ms poll, because `defaultCancelCheck` treated the flag
as authoritative on its own.

**Proposed fix ([#23281](https://github.com/infiniflow/ragflow/pull/23281),
merged):** remove the detached Redis flag path entirely. The DB STOPPING
status becomes the single cancel signal (`defaultCancelCheck`), which the
worker already polls every 500ms. The fixed model (`UseRedisFlag = FALSE`)
passes safety and the liveness property `StopSettles` (every accepted stop
settles terminally). This branch was cut before #23281 merged, so the code it
carries still contains the old Redis path; the counterexample models the
pre-#23281 design, not a regression introduced here.

### 2. Sync terminal-state absorption (`SyncTaskLifecycle.tla`, `TerminalAbsorption`)

TLC trace (5 states): `ClaimA → CompleteA → FailA`. `FailTask` guarded only
`status <> CANCEL`, so a late failure from an old claim rewrote a DONE task to
FAIL (and could overwrite a rescheduled/re-claimed run).

**Fix:** `FailTask` now loads the task `FOR UPDATE`, fires only on RUNNING,
resolves the connector from the task row, and settles the connector mirror by
pending work.

### 3. Sync scheduler discoverability (`SyncTaskLifecycle.tla`, `PendingWorkDiscoverable`)

TLC trace (4 states): `ClaimA → CreateB → CompleteA`. The scheduler scan only
discovers SCHEDULE tasks while `connector.status = "5"`. Three writes broke
that gate while pending work existed:

- `CompleteSyncTask`/`CompletePruneTask` mirrored DONE unconditionally; when
  `createScheduledTask` reused an existing SCHEDULE task it returned early and
  the connector reset (create branch only) never ran.
- `HandleTransientFailure` mirrored FAIL on budget exhaustion, stranding
  sibling SCHEDULE tasks of other KBs.
- `FailTask` (called with `connectorID = ""`) left the connector RUNNING
  forever after a context-load failure.

**Fix:** one settlement rule, `settleConnectorStatus`: lock the connector row,
then mirror the terminal status only when no SCHEDULE **or RUNNING** sync/prune
task remains for the connector, otherwise keep SCHEDULE. Applied in `FailTask`,
`HandleTransientFailure`, `CompleteSyncTask`, `CompletePruneTask`. The restore
paths (`RescheduleClaimed`, `RecoverRunning`) mirror SCHEDULE onto any connector
that is not CANCEL, so a restored row is never stranded under a FAIL/DONE
connector. Sibling B has its own claim and completion transitions, so the
model reaches `b = "Running"` and checks the settlement rule's RUNNING branch:
`SettlementCountsRunningSiblings` fails if exhausting A leaves the connector
terminal while B runs. The fixed model (`GuardedFail = TRUE`,
`SettleByPendingWork = TRUE`) passes.

### 4. Agent cancel join overwrites a timeout escalation (`AgentCancelContext.tla`, `EscalationConsistency`)

TLC trace: `CancelReq(Graceful) → JoinRead(Graceful) → Escalate →
SetModeImmediate → InterruptPublish → JoinStore(Graceful)`.
`buildCancelFunc` reads the mode, computes the join, and stores it while the
timeout goroutine calls `triggerImmediate` without holding `cancelMu`. The
blind store can overwrite Immediate with Graceful after the interrupt was
sent, leaving `interruptSent = TRUE` with a graceful mode. The model splits
`triggerImmediate` into its observable stores (`escalated`, mode, interrupt),
because `createError` can observe `escalated = TRUE` before the interrupt is
published; `EscalationConsistency` is therefore scoped to interrupt
publication.

**Fix:** the join store now compare-and-swaps and refuses to downgrade an
already-Immediate mode (`MonotonicJoin = TRUE`); a late graceful join can no
longer undo the escalation. The fixed model passes.

### 5. Knowledge-compile rebuild fence gaps (`KnowledgeCompileFence.tla`, `DataGeneration`)

One gap is fixed here; the other is modelled and documented, not fixed:

- **Expired lease keeps the token.** `CancelInflight` returned early when the
  claim lease had expired, leaving `claim_token` set. A worker that outlived
  its lease but was still running passed `withWriteLock` and repopulated the
  store after the clear (`Claim → Expire → RebuildCancel → RebuildClear →
  Write`). **Fix:** `CancelInflight` now clears the token whenever one is set,
  not only while the lease is live (`RevokeExpiredClaim = TRUE`).
- **Cancel and clear are separate transactions.** `RebuildDataset` commits
  `CancelInflight` before it takes the dataset lock for the store clear. A
  claim from another process can start between them, get a fresh token, and
  write after the clear (`Claim → RebuildCancel → Claim → RebuildClear →
  Write`). The in-process rebuild pause does not block other processes.
  Closing it needs the claim and the clear to share one lock/transaction or a
  persisted "rebuilding" gate; tracked separately.

### 6. Startup recovery stomping live workers (`SyncRecoverRunning.tla`)

TLC traces (current design): `Claim → Recover` violates `ScheduledNotLive`
(row rescheduled under its live execution); `Claim → Recover → Claim`
violates `NoOverlap` (two live executions of one task); `Claim → Recover →
Claim → Complete(old gen)` violates `NoStaleLanding` (the old execution
finalizes the newer claim). `RecoverRunning` reset every RUNNING row at any
instance startup, while the NATS queue group `RAGFLOW_SYNCER_WORKERS`, the
distributed connector lock, and the claim CAS all support multiple workers.

**Fix:** the claim-lease pattern from the knowledge-compile scheduler:
`ClaimTask` stamps `claim_token` + `claim_expires_at`; the worker heartbeats
the lease and aborts without settling when it is lost; `RecoverRunning` and
the redelivery path (`ReclaimExpired`) only reschedule rows whose lease
expired; settlement writes (`CompleteSyncTask`, `CompletePruneTask`,
`FailTask`, `HandleTransientFailure`, `RescheduleClaimed`) require the claim
token. The fixed model (`LeaseGated = TRUE`) passes `NoStaleLanding`; a stale
execution can never finalize a newer claim. `ScheduledNotLive` and `NoOverlap`
hold only when lease expiry implies the claiming execution stopped (a crash
or timely heartbeats). `SyncRecoverRunningDelayed.cfg` models the other
interleaving: a stalled heartbeat lets the lease lapse under a live worker,
recovery reschedules the row, and a new claim overlaps it. The model reports
those two violations; the stale execution is still fenced from settling by
the claim token. The connector/KB lock does not cover a job that is still
running after `collectResults` returns on cancellation, because `queue.Close`
does not wait for it. Document writes for the same document remain serialized
by the per-document sync lock, and the `content_hash` acknowledgment is limited
by its `location` check. This is a documented limitation, not a stale-write
path.

### 7. Lease-retry timers lost on restart (`LeaseRetryDurability.tla`)

TLC trace (current design): `Ack → Exit → LeaseExpire → MarkStuck` violates
`NoStuckLease`. `scheduleLeaseRetry` arms an in-memory `ScheduleTaskAfter`
timer and then acks the NATS delivery. If that process exits before the timer
fires, the timer is gone; startup recovery already ran and skips live leases,
and nothing periodically reclaims the lease after it expires. The row stays
RUNNING until a later process starts. This is a documented gap, not fixed in
this PR; the model also covers the alternative of a periodic reclaim scan
(`PeriodReclaim = TRUE`). The fixed configuration (`DurableRetry = TRUE`,
which keeps the retry alive across process exit) passes `NoStuckLease`.
`NoStuckLease` checks `state # "Stuck"` directly rather than accepting Stuck
when `DurableRetry = TRUE`, so a regression that clears the durable timer in
`Exit` still produces a counterexample.

## Verified designs (no counterexample)

- `MemoryTaskLease.tla` — terminal absorption, monotonic checkpoints, and
  leased-writes-only all hold for two workers with arbitrary lease expiry and
  retry ticks. `LeasedWritesOnly` records the writer and requires it to be the
  pre-write lease owner, so a reclaimed worker cannot land a checkpoint under
  the new owner. It covers writes into `Extracted`/`Stored`/`Completed`; the
  `Pending → Failed` transition of `MarkUnclaimedFailed` (raw-message storage
  failed before any claim) intentionally writes without a lease and is
  excluded. `MaxAttempt` bounds the explored claims; the DAO has no attempt
  limit, so the result covers at most `MaxAttempt` claims per task.
- `AgentSessionCancel.tla` — 33 distinct states: an abort always hits the run
  its cancel was published for. The check is recorded at observation time, so
  correctly targeted successive cancellations do not trip it. The detached-flag
  variant (`TokenGuarded = FALSE`, the ingestion #23266 shape) lets a stale
  cancel abort a newer run; the token-guarded Lua plus atomic stale-marker
  clear on registration prevents it.
- `AgentCancelContextFixed.cfg` — the monotonic join passes
  `EscalationConsistency`; `AgentCancelContext.cfg` (`MonotonicJoin = FALSE`)
  is the counterexample for the pre-fix blind store. The model updates the
  terminal state and closes `doneChan` in one action; `markDone` CASes the
  state before closing the channel, so `DoneClosedIffTerminal` is an
  abstraction-level property, not an equivalence that holds at every Go
  interleaving.
- `KnowledgeCompileFence.tla` — `NoStaleAck` and
  `CompletedReopensThroughPending` hold. `NoStaleAck` is scoped to one
  dataset lifecycle (publishing new work or starting a rebuild resets the ack
  generation). `KnowledgeCompileFenceLifecycle.cfg` is the reproducible PASS
  run for those two properties: 366 distinct states with no error. `DataGeneration`
  is **violated** by the documented cancel/clear window (see counterexample 5),
  and TLC stops there before finishing the lifecycle checks in the main config;
  `KnowledgeCompileFenceExpired.cfg` additionally reproduces the expired-lease
  token gap, and `KnowledgeCompileFenceUnfenced.cfg` the missing token re-check.
- `LeaseRetryDurabilityFixed.cfg` — a durable retry passes `NoStuckLease`; the
  current in-memory timer configuration is the counterexample for section 7.

## Scope notes

- Models are finite abstractions: run generations bounded by `MaxGen`, retry
  attempts by `MaxAttempt`, one connector with two tasks for the syncer.
  The interleavings that matter (delayed writes, crash recovery, concurrent
  claims) are fully explored within those bounds.
- The connector mirror still flashes RUNNING while any task runs, which
  temporarily delays discovery of sibling tasks until the running task
  settles. When settlement reopens the gate, the worker publishes the
  connector's SCHEDULE tasks (`ListScheduledTasksByConnector`), so siblings
  that startup recovery skipped under a live lease are discovered without a
  restart. This is the existing serialization design, not a stall.
