# TLA+ models of RAGFlow's implicit state machines

This directory holds [TLA+](https://lamport.azurewebsites.net/tla/tla.html)
specifications (Leslie Lamport, Turing Award 2013) for the implicit state
machines that drive RAGFlow's task lifecycles, plus the TLC model-checker
configurations used to exhaustively explore their interleavings.

## Running

```bash
cd tools/tla
# current-design models (expected: counterexamples for the two buggy designs)
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup IngestionTaskCancel.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup SyncTaskLifecycle.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config SyncTaskLifecycleAbsorption.cfg SyncTaskLifecycle.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config SyncTaskLifecycleDiscoverability.cfg SyncTaskLifecycle.tla
# fixed-design models (expected: PASS)
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config IngestionTaskCancelFixed.cfg IngestionTaskCancel.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config SyncTaskLifecycleFixed.cfg SyncTaskLifecycle.tla
# verified designs (expected: PASS)
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup MemoryTaskLease.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup AgentCancelContext.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config KnowledgeCompileFence.cfg KnowledgeCompileFence.tla
java -XX:+UseParallelGC -cp tla2tools.jar tlc2.TLC -workers auto -cleanup -config AgentSessionCancel.cfg AgentSessionCancel.tla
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
| 4 | Sync task lifecycle | SCHEDULE "5" / RUNNING "1" / CANCEL "2" / DONE "3" / FAIL "4" | `internal/dao/sync_task.go` (`ClaimTask`, `RescheduleClaimed`, `RecoverRunning`, `FailTask`, `HandleTransientFailure`, `CompleteSyncTask`, `CompletePruneTask`), `internal/syncer/task_worker.go` | `SyncTaskLifecycle.tla` |
| 5 | Connector status mirror | same enum as 4; doubles as enablement flag (CANCEL = disabled) and scheduler discovery gate (`connector.status = "5"`) | `internal/dao/sync_task.go`, `internal/dao/connector.go`, `internal/syncer/scheduler.go` | `SyncTaskLifecycle.tla` (`conn` variable) |
| 6 | Connector/KB lock lease | local map + Redis distributed lock, 24h TTL; execution deadline = lease − 5s margin | `internal/syncer/connector_lock.go`, `internal/syncer/task_coordinator.go` | lease-bounded execution inspected; no renewal path exists, deadline clamp keeps runs inside the lease |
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
(connector discoverability), and
[#23294](https://github.com/infiniflow/ragflow/issues/23294)
(task resume re-enabling a disabled connector; model
`SyncResumeDisable.tla` ships with its fix PR
[#23297](https://github.com/infiniflow/ragflow/pull/23297), based on main).

Fix PRs: [#23281](https://github.com/infiniflow/ragflow/pull/23281)
(ingestion), [#23282](https://github.com/infiniflow/ragflow/pull/23282)
(FailTask guard), and the connector-discoverability PR that carries this
toolkit (stacked on #23282).

### 1. Ingestion cancel flag race (`IngestionTaskCancel.tla`, `NoSpuriousCancel`)

TLC trace (7 states): `Claim → StopRunningCAS → DetectCancel → Retry → RedisSet → Claim`.
`stopActiveTask` performed the RUNNING → STOPPING CAS and then a *separate*
Redis `SET {task}-cancel`. The worker could observe STOPPING through the DB
fallback, finalize the stop, and the user could retry — all before the delayed
`SET` landed. The flag then cancelled the **new** run at the worker's pre-start
check or on its next 500ms poll, because `defaultCancelCheck` treated the flag
as authoritative on its own.

**Fix:** removed the detached Redis flag path entirely. The DB STOPPING status
is now the single cancel signal (`defaultCancelCheck`), which the worker
already polled every 500ms. Deleted: the `SET` in `stopActiveTask`,
`clearCancelFlag` and its call sites, the stale-flag clears in `runTask` and
`markStopped`. The fixed model (`UseRedisFlag = FALSE`) passes safety and the
liveness property `StopSettles` (every accepted stop settles terminally).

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

**Fix:** one settlement rule, `settleConnectorStatus`: mirror the terminal
status only when no SCHEDULE sync/prune task remains for the connector,
otherwise keep SCHEDULE. Applied in `FailTask`, `HandleTransientFailure`,
`CompleteSyncTask`, `CompletePruneTask`. The fixed model
(`GuardedFail = TRUE`, `SettleByPendingWork = TRUE`) passes.

## Verified designs (no counterexample)

- `MemoryTaskLease.tla` — 85 distinct states, depth 12: terminal absorption,
  monotonic checkpoints, and leased-writes-only all hold for two workers with
  arbitrary lease expiry and retry ticks.
- `AgentCancelContext.tla` — 8 distinct states: done-channel closure matches
  terminal states, handled-only-after-cancel, terminal absorption, and
  escalation consistency hold. (Recursive parent/child propagation and the
  graceful-mode bitset are abstracted; see the module header.)
- `KnowledgeCompileFence.tla` — 79 distinct states: merged data always
  belongs to a claim issued at or after the last rebuild clear, a landed
  ack is never older than a live newer claim, and completed absorbs. The
  unfenced variant (`Fenced = FALSE`) repopulates cleared state via a stale
  worker write — the token re-check inside `withWriteLock` is exactly what
  prevents it.
- `AgentSessionCancel.tla` — 33 distinct states: an abort always hits the
  run the cancel was published for. The detached-flag variant
  (`TokenGuarded = FALSE`, the ingestion #23266 shape) lets a stale cancel
  abort a newer run; the token-guarded Lua plus atomic stale-marker clear
  on registration prevents it.

## Scope notes

- Models are finite abstractions: run generations bounded by `MaxGen`, retry
  attempts by `MaxAttempt`, one connector with two tasks for the syncer.
  The interleavings that matter (delayed writes, crash recovery, concurrent
  claims) are fully explored within those bounds.
- The connector mirror still flashes RUNNING while any task runs, which
  temporarily delays discovery of sibling tasks until the running task
  settles; settlement now guarantees the gate reopens. This is the existing
  serialization design, not a stall.
