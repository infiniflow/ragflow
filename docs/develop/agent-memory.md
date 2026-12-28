# Memory capture and read-only recall

Memory records conversations captured automatically by a host
hook (Codex, DeepSeek Harness/DSH, WorkBuddy), stores the sanitized structured
turn as a Raw record, and lets an agent recall Raw, Fact and Observation records
through HTTP, the read-only Memory MCP tool group, or the CLI.

The desktop app contains a complete in-process RAGFlow (SQLite metadata,
embedded document engine, cache, queue and object storage). It does not need a
cloud login, a remote server URL or a deployed API key.

There is intentionally **no** `memory_add` tool, no CLI `add` command, no
free-form agent write endpoint, no transcript backfill, no historical scan,
and no Wiki integration or Knowledge page pipeline. Ordinary
`/api/v1/messages` writes and their defaults are unchanged. Knowledge page
read/write/search tools are not mounted because their backend does not exist
yet; only the three existing abilities below are exposed.

## Desktop local mode and trusted bindings

The desktop target selection is stored in one trusted local file shared by the
Hook queue, the CLI and Desktop management (0600):

```
<UserConfigDir>/ragflow/agent-memory/config.json
```

```json
{
  "version": 1,
  "default_host": "codex",
  "local_instance_id": "instance-...",
  "hosts": {
    "codex": {"memory_id": "mem-1", "mode": "read_capture", "agent_id": "codex", "user_id": "local-owner"},
    "dsh": {"memory_id": "mem-1", "mode": "read_only"},
    "workbuddy": {"memory_id": "mem-2", "mode": "disabled"}
  }
}
```

`server_url`, `mcp_endpoint` and `api_key` are not required in desktop local
mode. They remain optional fields for existing standalone/explicit remote
configs. `local_instance_id` is the stable identity of the desktop data
directory; dynamic ports and credentials are never stored as persistent
identity.

| Mode | MCP/CLI recall | Automatic capture |
| --- | --- | --- |
| `read_capture` | by read permission | queue + upload when write permission exists |
| `read_only` | by read permission | off; existing unconfirmed batches stay frozen |
| `disabled` | off | off; existing unconfirmed batches stay frozen |

No directory binding exists. A missing target never falls back to another
memory. The model cannot choose the memory: tool/CLI arguments expose no
`memory_id`, target host or server URL. CLI read commands use the current
shared selection directly: `default_host` wins when set; without it, multiple
readable hosts are accepted only when they point at the same memory, while
different memories fail closed instead of guessing.

### Dynamic local instance discovery

A running desktop API process writes a 0600 discovery record:

```
<UserConfigDir>/ragflow/agent-memory/desktop-instance.json
```

```json
{
  "version": 1,
  "instance_id": "instance-...",
  "pid": 12345,
  "endpoint": "http://127.0.0.1:49300",
  "mcp_endpoint": "http://127.0.0.1:49301/mcp/memory",
  "control_token": "<per-process desktop control credential>",
  "started_at": "2026-12-25T09:00:00Z"
}
```

The file is rewritten on every start; graceful shutdown removes it only when it
still names the same instance. The CLI re-reads it on every command and the
flush command re-discovers on every attempt, so a restarted desktop with a new
port is found again while an old port is never treated as identity. A queued
batch that names one `local_instance_id` is never uploaded to a different
desktop instance; if the desktop is closed the batch stays retryable until the
same instance is discovered again.

The desktop control credential protects management/configuration routes; Agent
MCP session credentials never authorize those routes. Loopback alone and the
desktop build's implicit local-owner auth are not sufficient for management:
`X-RAGFlow-Desktop-Token` must match the running process's control credential.

### Desktop in-process Memory MCP endpoint

The desktop API process also starts a loopback-only MCP listener at
`http://127.0.0.1:<dynamic-port>/mcp/memory` (returned by discovery and
`GET /api/v1/system/agent-memory/mcp`). It serves the three read-only tools
directly from the in-process `MemoryService`/`MemoryConnector`. It does not
forward to a remote URL, does not call `/api/v1/mcp/memory` over HTTP, and does
not require an upstream API key.

An Agent would connect with a per-session local credential
(`Authorization: Bearer <local-session-token>`); the credential is unrelated to
deployment API keys. The target memory comes from the trusted session's active
ReAct round snapshot; the client cannot select a target with
`X-RAGFlow-Memory`, tool arguments or another header.

The session/round lifecycle HTTP management routes are not exposed. There is
**no trusted Desktop wiring that creates or issues a local MCP session**, so
Desktop MCP cannot establish a session or a bound round and the loopback
endpoint rejects requests without a session token (HTTP 401). There is no
default session, default memory, fallback, auto-issuance or replacement route.
The internal `desktopmemory` manager/session/round code and its unit tests are
internal implementation only and are not exposed through the desktop HTTP
router.

Remaining trusted desktop settings routes (desktop build only, existing desktop
auth middleware plus loopback plus `X-RAGFlow-Desktop-Token`; responses never
return the control credential or stored API keys):

| Route | Purpose |
| --- | --- |
| `GET/PUT /api/v1/system/agent-memory` | Read/update host bindings, modes and default host |
| `GET/PUT /api/v1/system/agent-memory/mcp` | Read local MCP endpoint/three enabled tools or set `enabled_tools` subset |

The desktop-internal lifecycle is not exposed as Agent MCP tools. Host-side
automatic registration of the endpoint/session and launch-time round callbacks
for Codex/DSH/WorkBuddy are not supported; the endpoint/session token must be
delivered through a trusted launch channel.

Behavior and failure boundaries:

- HTTP protocol: `initialize` (2025-11-25 and earlier supported versions),
  `notifications/initialized` (HTTP 202, empty body), `tools/list` and
  `tools/call`; request bodies are capped at 1 MiB.
- A valid session with no active round can initialize/list the three tools;
  `tools/call` returns `isError=true` with `SCOPE_UNAVAILABLE`.
- Active rounds are immutable snapshots. A target switch during an active round
  keeps that ReAct on the old memory; a second active round returns
  `ROUND_ACTIVE`; after ending the round, the next round snapshots the new
  memory. Concurrent sessions keep independent snapshots.
- Every request reloads the trusted config. A missing/disabled host target
  blocks the active session (`SCOPE_UNAVAILABLE`), deleted/expired sessions
  return 401, and `MemoryService` permission/visibility checks fail closed with
  no fallback to another memory. ReadOnly permits read only; Disabled stops
  both MCP and CLI reads.
- Status/errors/logs never include the control credential, session token or API
  key. MCP `tools/list` contains only the three tools enabled in config; no old
  `memory_search`/`memory_get` or page tools are registered.

The ordinary standalone `POST /api/v1/mcp/memory` remains available on server
deployments with existing auth + `X-RAGFlow-Memory` and exposes the same three
tools. Ordinary `POST /api/v1/mcp` is unchanged.

## Capture API

`POST /api/v1/memories/:memory_id/raw` accepts only a capture batch:

- Headers: existing authentication; on desktop local mode the existing desktop
  owner middleware applies. The endpoint sits behind `ToggleMemory()`.
- Body limit: 1 MiB. Unknown fields and trailing JSON are rejected.
- Fields: `idempotency_key`, `host`, `user_id`, `agent_id`, `session_id`,
  `messages[]`.
- Each turn has `user_input`, `agent_response`, `conversation_at`, optional
  sanitized `execution[]`, `attachments[]`, `execution_omitted`, `turn_status`.
- Success returns `{id, type:"raw", origin:"hook", status:"saved",
  deduplicated}`.

Write path ordering:

1. SQL reservation `memory_capture_operation` (idempotency key hashed with
   tenant, memory and authenticated principal; payload hash; no text stored).
   The server re-redacts every turn before hashing/persisting and rejects a
   `user_id` that differs from the authenticated principal.
2. Raw document is persisted in the document engine (`raw_input_json` carries
   the structured message, original time offset and resolved vector dimension;
   the vector is omitted until asynchronous fill).
3. SQL `memory_raw_source` (visible, version 1, vector_ready=false) and the
   `memory_capture_operation` `saved` state are committed together.
4. If Facts is enabled for the memory, a pending `memory_task` is created with
   `raw_source=true` and `source_version=1`; no model is called on the request
   path.
5. Same key + same payload returns the same Raw ID (`deduplicated=true`); same
   key + different payload returns `IDEMPOTENCY_CONFLICT`.

Visibility changes (disable/restore/forget) update the current
`memory_raw_source.visible`/`forgotten` state and increment `version`.
Extraction tasks pin the version and fail closed when the source is withdrawn
or superseded. Message detail readback checks the current source state.

Raw IDs use the shared kvrocks auto-increment generator. Infinity keeps the
integer types of `message_id` and `source_id` and adds `origin_kwd`,
`host_kwd` and `raw_input_json` to the message mapping.

Migration 31 creates two tables. Both include the standard creation and
update timestamps in addition to the fields below.

| Table | Fields | Responsibility |
| --- | --- | --- |
| `memory_capture_operation` | id, memory_id, payload_hash, raw_id, state, next_check_at | Reserve a Raw ID, detect conflicting retries and resume incomplete saves. |
| `memory_raw_source` | id, memory_id, raw_id, version, visible, forgotten, vector_ready, next_vector_retry_at | Check source validity and schedule vector retries. |

The reservation key still includes tenant and principal identity. The task
reads the host from the message. Vector recovery reads the dimension from
the structured Raw input.

Asynchronous embedding (`ReconcileRawVectors`, called by the existing memory
reconciler) fills the vector column in place and marks `vector_ready`; an
unavailable embedding endpoint leaves Raw readable and schedules retry. Known
builtin embedding models (`BAAI/bge-small-en-v1.5` 384, `BAAI/bge-m3` and
`Qwen/Qwen3-Embedding-0.6B` 1024) provide their configured dimension in desktop
local mode so Raw capture works offline while vector backfill retries.

## How a captured turn becomes Facts input

Capture determines what can be read back. Facts preparation selects a
subset of that stored evidence for extraction. Both stages use deterministic
rules and require no additional model call.

1. **Identify the speaker and pair events.** DSH accepts user messages with
   a user source or no source. It skips tagged runtime and skill injections
   and keeps public assistant text. Hook adapters associate tool calls and
   results by call ID when available. A missing result has unknown status.
2. **Sanitize before storage.** The CLI and the capture service apply
   `RedactTurn`. Known credentials, passwords in connection strings,
   authorization headers, signed URLs and inline data are masked or removed.
   Pattern matching cannot identify every sensitive value. Attachments keep
   metadata only. The product's own recall calls lose their returned evidence
   to prevent feedback. Tool input, output and diff are each bounded to 512
   Unicode code points. The CLI keeps the last 200 execution items per turn.
3. **Select evidence for Facts.** Skip self-recall and routine successful
   reads. Require explicit success for file changes. Retain build and test
   outcomes. Match retries before shortening fields. A failure opens a group
   keyed by the operation and its target. Keep a representative failure and
   the last attempt with a repeat count. Independent edits stay separate.
4. **Bound evidence and split windows.** Output and error each get 320 code
   points, diff 360, input, query and summary 240 each, command 300 and task
   220. Keep up to six progress entries of 220 each. Above the 12,000-point
   execution budget, drop lower-priority items first, oldest first on ties,
   protecting the last item. User questions and final answers are outside
   this budget. Fit complete turns into 3,000-point windows where possible.
   Split long turns at event boundaries, then split oversized events.
   Continuations can include up to 400 points of read-only task context
   outside the source span.

For example, two timeouts followed by a successful calendar lookup remain
three attempts in Raw. Facts can see one timeout and the final result with
`repeat_count=3`. A successful lookup reporting no availability provides
no evidence of a reservation.

See `internal/memory/redact.go`, `internal/memory/execution.go`
and `internal/service/memory_hook_facts.go` for the corresponding rules.

## Read-only recall

Retrieval and detail use the ordinary Memory HTTP response format.
The CLI and MCP adapt records to their own output formats.

- `POST /api/v1/memories/{memory_id}/retrieve` returns ordinary message rows
  in `data`. Use top-level `types` to select records. The optional
  `similarity_threshold` and `keywords_similarity_weight` are top-level
  parameters. Filters such as `host` and `session_id` narrow results within
  the authorized memory.
- `GET /api/v1/messages/{memory_id}:{message_id}/content` reads one message.
  Use the returned `message_id` after the literal colon. Source visibility
  applies to readback.

For conclusions, send the following retrieval body.

```json
{"query":"Saturday availability","types":["memory_facts","observation"],"limit":5}
```

For recent original messages, use an empty query and the Raw type.

```json
{"query":"","types":["raw"],"host":"codex","limit":5}
```

The CLI and MCP present search previews in `results`. Their record IDs are
strings. Read a record by ID to see the full stored content.

### Ranking and source links

The CLI sends Raw searches to the standard retrieval endpoint, which can
combine keyword and vector results. MCP searches Raw messages by keyword
without requiring an embedding model. Both support browsing recent messages
with an empty query. The same query can return different rankings.

When a search explicitly includes Observations, the service resolves their
`sources` for the returned page. Detail reads use the same resolver. Each
entry keeps the Fact ID and omits the Raw ID value if that source was
withdrawn. The CLI consumes these links directly.

A request for exactly `memory_facts` and `observation` reports a disabled
Facts pipeline with application code 409. Adding `raw` keeps mixed retrieval
available. Browsing counts visible rows toward the offset and continues
scanning until the page fills or results run out. Ranked searches filter
withdrawn Raw rows before reranking and paging the existing candidate pool.
The service checks Raw visibility in batches of up to 500 source keys.

### MCP tools (three)

`POST /api/v1/mcp/memory` (standalone) and the desktop local endpoint expose
exactly these three fixed-scope read-only tools; old `memory_search`/`memory_get`
are not registered:

- `memory_search_facts`: Facts and Observations; args `query`, `limit`,
  `preview_chars`, `host`, `agent_id`, `session_id`, `user_id`. Facts disabled
  returns `PIPELINE_DISABLED`.
- `memory_search_messages`: Raw messages; same args; empty query browses
  recent messages.
- `memory_read_record`: required `id`; reads complete Raw/Fact/Observation.

Unknown fields (including `scope`, `memory_id`, `server_url`, `fact_options`,
credentials) are rejected. Tool failures use `isError=true` and
`structuredContent.error`. Page tools `memory_search_pages`, `memory_read_page`,
`memory_write_page`, `memory_patch_page` are not mounted (no Knowledge page
backend yet).

### CLI (three read commands)

```bash
ragflow-cli memory search-facts [query] \
  [--limit N] [--preview-chars N] [--filter-host HOST] \
  [--agent-id ID] [--session-id ID] [--user-id ID] \
  [--output json|plain]
ragflow-cli memory search-messages [query] ...same flags...
ragflow-cli memory read-record <id> [--output json|plain]
```

The desktop build uses `ragflow-desktop-cli`. Read commands accept no
`--config`, `--scope`, `--memory-id` or `--host`, ignore shell config/host
environment overrides, and resolve the current shared trusted selection from
`default_host` (or the unique memory shared by multiple readable hosts) without
consulting the Hook queue, so a target switch takes effect immediately. When
readable hosts point at different memories and no `default_host` is selected,
recall fails closed. They discover the running local desktop instance and
require the discovered stable `instance_id` to equal the config's
`local_instance_id`. Disabled/read-only checks apply before recall.
`--filter-host` only filters the source `host` of search results; it never
selects the target memory. When no matching local instance is running and no
legacy explicit remote config exists, read commands fail with
`DESKTOP_UNAVAILABLE` (exit 1). `search-facts` selects Facts and Observations.
`search-messages` selects Raw messages.

## Hook queue, flush and instance binding

```bash
ragflow-cli memory hook --host codex|dsh|workbuddy [--config PATH] < event.json
ragflow-cli memory flush [--batch ID] [--output json|text] [--config PATH]
```

The Hook is strictly local and never performs network I/O; it redacts before
truncating and persists only sanitized turns. It keeps queueing when Desktop is
closed. Defaults: 5 turns, 32000 code points, 5 idle minutes, session end; target
switch seals completed old-memory turns and keeps unfinished old turns bound to
the old memory. Events without an explicit turn id are only attributed while the
host+session has a single memory buffer: after a target switch, late/replayed
no-id Stop or tool events are ignored instead of being written into the new
library, while explicit turn ids keep routing to their bound turn and normal
single-library no-id hosts keep capturing. Capacity 256 MiB; incomplete
temporary turns expire after 24h while completed/interrupted turns are promoted
to ready; batches over 1 MiB are quarantined with diagnostics.

Flush seals idle-ready turns and submits batches:

- Default discovery finds the current local desktop instance dynamically;
  no server URL or API key is needed. A batch freezes memory/host/agent/session,
  capture-time principal, stable instance id and idempotency key; the temporary
  port is not frozen. An identity change before sealing is therefore detected
  as `identity_changed` rather than silently uploaded as the new identity.
- Desktop closed or missing/different `instance_id`: batch stays retryable
  without incrementing an upload attempt and is retried only once the same
  stable instance is discovered on its new port.
- Unreachable/receipt-timeout: keeps the batch retryable; an unconfirmed
  submission is retried with the same frozen key and quarantined after 3
  attempts with the file preserved.
- Auth/identity/mode failures freeze the batch; `queue retry` marks it pending
  again and `queue discard --yes` removes local data. Uninstall preserves queue
  files.
- Reminder output is one-shot on first prompt and after compaction, naming
  `memory_search_facts`, `memory_search_messages` and `memory_read_record`.

Management commands: `status`, `queue list|retry|discard` (no `add`).
Linux scheduling writes user units (`ragflow-memory-flush.service/.timer`,
`OnCalendar=*:0/1`) and uses non-blocking `systemctl --user start --no-block`;
disabling/uninstalling one host removes the scheduler only when no other host
still uses `read_capture`. On macOS/Windows the Hook wake-up starts a detached
local `memory flush` process as the fallback instead of silently dropping
flush; those platforms do not yet have a periodic timer, so an idle turn below
the sealing threshold is flushed by the next hook wake or a manual flush. Hook
local processing never blocks on systemd/network.

## Host integrations and packaging

`ragflow-cli memory setup` defaults to discovering the local desktop instance and
verifying identity/target through its local API with the desktop control
credential; no `--server` or API key is required. It writes the trusted config
(including `local_instance_id`), installs host hook/plugin unless `--no-hooks`,
and installs the Linux scheduler unless `--no-scheduler`. `--mode disabled` is
equivalent to `--disable` and freezes unconfirmed batches. It never copies
credentials into host config files.

- **Codex**: native command hooks merged into `$CODEX_HOME/hooks.json` for
  SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, Stop, Interrupt,
  SessionEnd, PreCompact, PostCompact, SubagentStart, SubagentStop.
- **DSH**: native Cordis plugin `plugins/dsh-ragflow-memory` listening to
  `session/created` (Cordis emit) and `session/event` + `agent/pre-step`;
  `turn/end.data.reason` is decoded as DSH's tagged object; reminders use a
  `notice` source with summary; child sessions attach task/tool evidence/result
  to the parent via SubagentStart/UserPrompt/SubagentStop. Setup stages the
  plugin and writes a Cordis `insert` patch for `dsh --patch` or merging into a
  profile patch layer; the real DSH profile is not edited and setup reports
  `host_configured=false` until the user mounts that patch.
- **WorkBuddy**: hooks merged into `$WORKBUDDY_HOME/settings.json`; uses
  `generation_id` when present and never substitutes `messageId`/`traceId`.
  Protocol references: <https://www.workbuddy.ai/docs/zh/cli/hooks> and
  <https://www.workbuddy.ai/docs/cli/hooks>. Documented input fields include
  `session_id`, optional `generation_id`, `cwd`, `hook_event_name`,
  `tool_name/tool_input/tool_response`, `prompt`, `last_assistant_message`,
  Claude-style `hooks`, and ignored `transcript_path`. Desktop hosts can emit
  a different event subset (especially PreCompact/PostCompact/SessionEnd/
  SubagentStart/SubagentStop), `agent_id`/`agent_type`/`interrupt` fields, and
  `hookSpecificOutput` reminder support; missing `generation_id` degrades to
  stable prompt dedup/incomplete marking.

Desktop packaging (`desktop/stage-sidecar.sh` and platform Tauri resource
configs) stages both `ragflow-desktop` and `ragflow-desktop-cli` beside the
bundled resources plus the DSH plugin source; setup resolves the bundled CLI and
plugin from the executable's resource tree so Hooks can invoke the CLI without
asking the user for a separate binary path. The desktop app does not
automatically register the desktop MCP endpoint/session with Codex, DSH, or
WorkBuddy.

## Testing and boundaries

- Unit tests: `internal/memory` (protocol/redaction/adapters),
  `internal/desktopmemory` (local MCP protocol, three tools, unbound/ReadOnly/
  Disabled, session isolation, concurrent round snapshots, enabled-tool filter),
  `internal/mcp` (standalone three tools/auto target), `internal/cli` (three
  fixed-scope commands, local discovery setup/read/flush/restart/offline,
  queue), `internal/handler`, `internal/service`, engine packages.
- Desktop build: `bash build.sh --desktop`.
- DSH plugin sample test: `node plugins/dsh-ragflow-memory/test.mjs`.
- `TestAgentMemoryCaptureAcrossEngines` is an integration-tier test covering the
  capture write path, Raw read/search, vector backfill, withdrawal, and
  extraction task checks against MySQL plus Elasticsearch, OpenSearch, and
  Infinity; it requires the service environment variables documented in the
  test file.
- Out of scope: real Codex/DSH/WorkBuddy host processes, host-side automatic MCP
  registration/round callbacks, real model/embedding providers, and Knowledge
  page APIs/tools.
