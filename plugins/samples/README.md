# Offline host protocol samples

These files are offline fixtures for adapter and queue tests. They are not
recordings from real hosts and were not read from a user transcript.

- `codex/`: command hook JSON using Codex's `hook_event_name` fields.
- `dsh/session_events.json`: native DSH session-log event vocabulary
  (`session/created`, `turn/start`, `user/message`, `step/start`, `tool/call`,
  `tool/result`, `assistant/message`, `turn/end`) for the plugin digest tests.
- `workbuddy/`: WorkBuddy desktop hook JSON.

## WorkBuddy protocol fields and limits

Public WorkBuddy/CodeBuddy CLI hook documentation:

- <https://www.workbuddy.ai/docs/zh/cli/hooks> and <https://www.workbuddy.ai/docs/cli/hooks>
- Documented input fields: `session_id`, optional `generation_id` (the docs
  state it must not be replaced by `messageId` or `traceId`), `cwd`,
  `hook_event_name`, `transcript_path` (ignored by this adapter).
- Documented event payload fields include `tool_name`, `tool_input`,
  `tool_response`, `prompt`, and assistant/stop result fields such as
  `last_assistant_message`; Claude-style `hooks` groups are documented for the
  CLI/settings surface.

Desktop-specific behavior and limits:

- The desktop settings location and `hooks` map shape
  (`~/.workbuddy/settings.json`) follow the public WorkBuddy hook/integration
  documentation and installer support; a desktop host can use a different
  settings migration path.
- A desktop host can emit only a subset of the CLI hook events listed in
  `workBuddyManagedEvents` (in particular `PreCompact`/`PostCompact` and
  `SessionEnd`), and `agent_id`/`agent_type`/`interrupt` fields can differ from
  the CLI shape.
- A desktop host's Hook reminder support can differ from the full
  `hookSpecificOutput.additionalContext` contract on every event; the CLI emits
  both `hookSpecificOutput.additionalContext` and top-level
  `additionalContext`.
- `generation_id` is the only valid turn identifier; when it is absent the
  queue uses stable prompt dedup/incomplete marking and never substitutes
  `messageId` or `traceId`.
