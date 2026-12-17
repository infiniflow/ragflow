---
sidebar_position: 6
title: Database Change Log
sidebar_label: Database Change Log
slug: /database_change_log
sidebar_custom_props: {
  categoryIcon: LucideFileClock
}
---

# Database Change Log

A record of the schema and data changes the Go backend applies to a RAGFlow database, and of the version or schema checks that decide which of them still have to run.

## How the historical baseline tracks versions

- The marker is a row in `system_settings` with the key `mysql_migration.database.version`.
- For version-gated steps, the marker prevents a migration step from running again after that step has completed successfully.
- Go defines the versions as constants: `modelMigrationBaseVersion` and `modelMigrationTargetVersion` in [migration_version.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/migration_version.go), `conversationHistoryTargetVersion` in [conversation_history_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/conversation_history_migration.go), `knowledgebaseParserConfigTargetVersion` in [migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/migration.go), and `ingestionParserConfigTargetVersion` in [ingestion_parser_config_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/ingestion_parser_config_migration.go). The two parser-config constants share `v1.0.0-rc2.dev1`. The DSL multi-version backfill is gated by `dslVersionTargetVersion` (`v1.0.0-rc3.dev6`) in [dsl_version_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/dsl_version_migration.go). Resource-owner IDs are backfilled through `resourceUserIDMigrationTargetVersion` (`v1.0.0.1`) in [resource_user_id_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/resource_user_id_migration.go). Legacy ingestion component params are normalized through `ingestionLegacyConfigTargetVersion` (`v1.0.0.2`) in [ingestion_legacy_config_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/ingestion_legacy_config_migration.go). Legacy `license` rows are handled through `licenseV1CleanupTargetVersion` (`v1.0.0.7`) and `licenseV2PreservedTargetVersion` (`v1.0.0.8`) in [license_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/license_migration.go). The enterprise-only step that converts superuser-configured provider rows to system providers is gated by `superuserModelProviderScopeTargetVersion` (`v1.0.0.9`) in [superuser_model_provider_migration_ee.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/superuser_model_provider_migration_ee.go); it uses the separate marker `mysql_migration.enterprise.superuser_provider.version`.
- The current permission migration targets `permissionMigrationTargetVersion` (`v1.0.0-rc3.dev4`) in [permission_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/permission_migration.go). Tenant default-model migration targets `tenantDefaultModelsTargetVersion` (`v1.0.0-rc3.dev5`) in [tenant_default_models_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/tenant_default_models_migration.go).
- The compilation queue split records `knowledgeCompileQueueTargetVersion` (`v1.0.0-rc3.dev5`), defined in [knowledge_compile_queue_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/knowledge_compile_queue_migration.go), after both queues finish. Source-column presence controls the queue copy even when the marker already contains this or a newer version.
- A version-gated step runs when the stored version is lower than the step's version. Versions are compared with Python PEP 440 semantics, where a `dev` prerelease sorts *before* the release it precedes (`v1.0.0-rc1.dev1` < `v1.0.0-rc1`). A missing or unparsable marker never skips a step.

## Explicit migration history

Standalone startup applies pending migrations before launching services.
Run `ragflow_server --migrate` to apply them separately or before starting
individual services against an uninitialized or older database.
The runner records completed changes in `database_version`, using the
highest ID as the database version. ID 0 records completion of the historical
upgrade below. Application startup requires the same version as the binary.
The baseline uses the historical `system_settings` marker. Migration `000001`
deletes the `mysql_migration.database.version` setting after the baseline
completes. Other system settings are preserved.

After the historical baseline and steps through `000008`, `000009` adds
`conversation_message.turn_view` if the column is missing. Older messages
keep a null snapshot. `000010` creates `chat_turn` and `chat_turn_operation`
and verifies the request, active session and heartbeat indexes. MySQL uses
`utf8mb4_bin` on both tables for case-sensitive receipt IDs. Apply both
steps before enabling the updated chat services. Active turns hold a unique
session slot until they finish. Receipts follow the session lifetime.

If an executor dies, verify that its process and any remote work have stopped
and that its tool bindings have been revoked. A superuser can then submit 1–100
distinct, verified turn IDs to `POST /api/v1/admin/chat-turns/confirm-exit` on
the admin service with the usual `Authorization` header and a JSON body such as
`{"turn_ids":["turn-a","turn-b"]}`. The `confirmed` count includes only newly
confirmed active slots in `recovering` or `deleted` state. The next recovery
scan fences and releases those slots. A count of zero can mean the scanner
has yet to mark a stale turn as `recovering`. Check the receipt and retry
the same verified IDs once recovery begins. Repeating the request is safe.

Migrations `000004`, `000006` and `000008` rewrite stored `parser_config` in
`knowledgebase` and `document`. `000004` normalizes the PDF family onto a `parse_method` engine
token plus `layout_recognizer` instance. `000006` normalizes the image family
onto the `ocr_enabled` switch, `parse_method` engine token, `layout_recognizer`
reference, and `image_vision_model_id` override; it consumes the retired
`ocr_model_id` and `deepdoc_instance_id` keys. `000008` moves XiaomiOCR
composite selectors into `layout_recognizer` and sets `parse_method` to
`xiaomiocr`, including setups with a DeepDoc placeholder. The steps are
idempotent. A row whose image setup has a wrong-typed legacy field is left
untouched by `000006` and reports an explicit error at parser construction
time. Apply these migrations before starting services that read these configs.

Migrations `000012` and `000013` add and backfill the columns a zero-copy source
records its address in: `document.source_locator` / `source_revision` /
`source_dir`, `file.source_identity` / `source_locator`,
`connector.root_identity` / `source_state`, and `connector2kb.import_mode`.
Every column is nullable or defaulted, so existing rows keep their meaning (a
NULL locator is still "RAGFlow holds the copy"); existing bindings default to
`import_mode = 'copy'`. `000012` only adds a column when it is missing, so
rerunning it after a partially applied upgrade is a no-op; `000013` derives
`source_dir` from `source_locator` for rows that already have a locator (a no-op
on an upgrade from upstream main, where no zero-copy rows exist yet; it repairs
databases that ran an earlier draft of this branch). An existing store needs
both: the SQLite path creates missing tables but never alters an existing one, so
without them a server started against an older database keeps failing every
document-list request with `no such column: source_dir`.

Migration `000015` runs after `000014`. It repairs the owner's chat and
embedding defaults while keeping display names separate from model IDs.
When the embedding model resolves uniquely, it writes the ID to both
`knowledgebase.embd_id` and `tenant_embd_id`. It repairs dangling IDs and
preserves conflicting live selections. Existing vectors stay unchanged.

For datasets and documents, the migration moves a flat `parser_config.llm_id`
to the matching Extractor when there is a single target. Explicit node choices
and the model in the bound pipeline version take precedence. Step `000015`
leaves malformed configs unchanged and logs the table and row ID. Review the
warnings for unresolved models before retrying failed ingestion jobs.

Migration `000002` adds nullable connector name, dataset name, owner user ID,
nickname, and email snapshots to `sync_logs`. New sync and prune tasks capture
these values on creation; Admin history and name filters read the stored values.
Existing rows are filled from resources still present at upgrade time, preserving
any values already captured. Missing resources remain unknown. This does not
reconstruct historical names or ownership. The migration can be retried after an
interruption. Apply it before starting the updated API/admin/syncer services.
The added columns can remain on rollback; the migration runner's database-version
check still applies. Identity snapshots follow the sync log's retention. Retained rows no longer
depend on live resources; existing user-deletion and rebuild operations that
remove whole sync logs keep their behavior.

Migration `000016` converts remaining model references in the exact form
`model@instance@provider#tenant_id`. It first uses an existing `tenant_*_id`
backup only when it names a model in `tenant_model`. Otherwise, it requires a
unique exact match on model name, instance name, and provider name, with both
provider `tenant_id` and `user_id` equal to the suffix tenant ID. Successful
conversions update an existing backup column or JSON key when present. Invalid,
unmatched, and ambiguous references remain unchanged. The migration adds no
columns or JSON keys and does not process `pipeline_operation_log`.

Connector schema upgrades remain in `internal/dao/connector_identity_migration.go`.
Startup checks for a missing revision column even when the numbered database
version is current. `ragflow_server --migrate` applies the idempotent DAO step
under the migration lock without replaying the baseline or advancing a version
marker. Community builds create no enterprise identity table.

### Historical baseline execution order

The baseline runs from [the legacy migration wrapper](https://github.com/infiniflow/ragflow/blob/main/internal/migration/legacy.go).

1. `RunMigrations` — manual, idempotent steps plus the two versioned tenant model steps. This includes `migrateColumnWidths`, which widens `pipeline_operation_log.pipeline_title` (`ALGORITHM=COPY`), `tenant.name` (`ALGORITHM=INPLACE`), and the `tenant_*id` model-reference columns only when the existing column is narrower. Runs *before* `AutoMigrate` because it has to observe the legacy schema.
2. `migrateIngestionLogRunIdentity` — ingestion log columns and indexes.
3. `migrateUserTenantDuplicates` — deduplicates memberships before `AutoMigrate` creates their unique index.
4. `AutoMigrate` — converges every ORM model, including the compilation queue tables. Existing MySQL `datetime` columns retain their stored fractional-second precision.
5. `migrateConversationHistory` — writes parent payloads directly to the message tables created by `AutoMigrate`. It also copies and drops any reference tables left by an earlier migration.
6. `migrateIngestionParserConfigs` — converts ingestion settings on datasets and documents, then invokes the existing `migrateKnowledgebaseParserConfig` cleanup. Both run after the conversation backfill because they advance the shared marker.
7. `migrateTenantModelMaxTokens` — backfills model context windows before advancing the marker to its target.
8. `migratePermissions` — applies the cumulative permission migration through `v1.0.0-rc3.dev4`. The enterprise hook runs before the shared version check.
9. `migrateTenantDefaultModels` — moves tenant-wide model selections to owner memberships, drops the tenant columns, and records `v1.0.0-rc3.dev5`.
10. `migrateTenantModelProviderUserUniqueIndex` — reconciles provider ownership indexes.
11. `migrateKnowledgeCompileQueues` — copies the existing compilation queues and drops their source columns, then records `v1.0.0-rc3.dev5` if the marker is older. It runs after tenant default-model migration so the queue split cannot make that step skip its data changes. Queue copying remains gated on source-column presence even when the preceding step has already recorded `dev5`.
12. `MigrateDSLVersionColumns` and `BackfillDSLVersionBindings` — add pipeline version columns and bind existing dataflow canvases, then record `v1.0.0-rc3.dev6`.
13. `migrateResourceUserIDs` — backfills resource `user_id` values from their owner columns and records `v1.0.0.1`. `AutoMigrate` creates the columns before this step runs.
14. `migrateIngestionLegacyConfigs` — normalizes top-level flat and component-node legacy ingestion params in datasets, documents, and custom canvas DSLs, then records `v1.0.0.2`.
15. `migrateAgentSessionVersions` — restores live drafts for automatically pinned sessions, removes obsolete workflow storage, and records `v1.0.0.6`. Desktop SQLite runs this step after converging the schema.
16. `migrateLegacyLicense` — decrypts each `license` row and deletes only V1 payloads, recording `v1.0.0.7` when a row was deleted and `v1.0.0.8` when every row is valid V2. This clears V1 license payloads that `DecodeLicenseV2` cannot parse while preserving valid V2 licenses; the admin creates a fresh V2 trial license on startup when the table is empty. A payload that cannot be classified leaves the whole step a no-op: no row is deleted and no version is recorded.
17. `migrateSuperuserModelProviderScope` (enterprise only) — reads users with `is_superuser = 1` and clears `tenant_id` and `user_id` on their `tenant_model_provider` rows, then records `v1.0.0.9` in `mysql_migration.enterprise.superuser_provider.version`. Superusers configure providers through the admin API where providers are system scoped, so the tenant-scoped rows copied from legacy `tenant_llm` data are not reachable for them. The stage runs after the tenant model data migration and the `user_id` backfill in `migratePermissions`. If a system provider with the same `provider_name` already exists, the duplicate tenant-scoped row is removed and its `tenant_model_instance` / `tenant_model` references are repointed to the system row so the user-scoped unique index stays valid. The community build runs a no-op stub: providers there are always user-scoped.
18. `MigrateConnectorIdentitySchema` — ensures `connector.config_revision` with zero as the initial value and preserves stored configuration and revision values. Its enterprise hook creates the document identity evidence table.

18. `MigrateChatChannelConversations` — changes `conversation.source` from `normal` to `chat_channel` only for historical rows without a recorded creator whose `channel:<channelID>:<externalChatID>` name and SHA-256 conversation ID agree, with an existing channel and dialog in the same tenant. It preserves IDs, creators, timestamps, names, and history. Disabled channels and previous dialog bindings are included when the stored identity is provable; runtime authorization still checks the active binding.

The baseline also ensures `user.last_login_tenant`, adds conversation-list indexes, ensures `ingestion_task.pipeline_log_id`, and seeds system settings.

This channel-conversation repair is DAO-owned and has no numbered migration or version marker. The historical baseline repairs eligible raw-name chat rows. Already-initialized databases repair eligible chat and agent sessions on their next authorized channel message; startup does not scan conversations or require a migration solely for this repair. Only the `source` column changes, so existing conversation history is reused without recreating channels.

Channel conversations created after the display-name change on October 22, 2026 and before source classification on November 18, 2026 cannot be identified by that bulk scan: their `(channel: <name>) <first query>` titles no longer contain the external chat ID. On the next authorized channel message, `RepairChatChannelConversation` uses the external chat ID and the currently bound target to identify the exact SHA-256 session. It repairs `conversation.source = normal` for chats and `api_4_conversation.source = agent` for agents only when the stored name has the historical channel display marker or the exact raw channel name. The channel must be active and its target must belong to the same tenant. Channel-use and target-run permission are checked before this DAO repair, and the source guard is checked again afterward. Recorded creators, other metadata, and history are preserved. Ordinary titles, removed display markers, incomplete markers, MD5-derived IDs, cross-tenant rows, and otherwise ambiguous sessions are not repaired.

Agent channel sessions created between `2103235` (#22031) and `832db8a5de` (#22090) used only the first query as their title, without a channel marker. They cannot be distinguished safely from ordinary agent sessions by this repair and remain unchanged.

The baseline also runs `SeedCanvasTemplates`. It seeds only workflow templates and removes stale `canvas_template` rows. Ingestion pipelines, including Outline, Summary, and Enriched, are served from the embedded built-in catalog rather than seeded into that table. Existing user-owned pipeline copies are unchanged.

## Version overview

| Database version  | Scope                                                                                                        | Gate                               |
|-------------------|--------------------------------------------------------------------------------------------------------------|------------------------------------|
| `v0.26.0`         | Rebuild the tenant model tables from `tenant_llm` and normalize stored model ids                             | `modelMigrationBaseVersion`        |
| `v0.27.2`         | Seed factory-declared models, merge `model_type` into an integer bitmask, populate `tenant_*_id` only for a unique match by tenant, provider, instance, name and type | `modelMigrationTargetVersion`      |
| `v1.0.0-rc1`      | Backfill messages and references directly into message rows for databases with parent payloads                | `conversationHistoryTargetVersion` |
| `v1.0.0-rc2.dev1` | Convert Python ingestion settings in dataset/document `parser_config` onto pipeline components, then remove retired dataset `raptor` / `graphrag` sections | `ingestionParserConfigTargetVersion` / `knowledgebaseParserConfigTargetVersion` |
| `v1.0.0-rc3.dev1` | Permission ownership columns, nullable inviters, and unique tenant memberships | Historical permission target; included in the current cumulative permission migration |
| `v1.0.0-rc3.dev2` | No standalone community migration is defined in the checked-in code or its history | No separate community gate |
| `v1.0.0-rc3.dev3` | Tenant role support, user-scoped model providers, and enterprise migration-marker separation | Historical permission target; provider index reconciliation uses schema checks |
| `v1.0.0-rc3.dev4` | Normalize legacy tenant invitation roles and statuses | `permissionMigrationTargetVersion` |
| `v1.0.0-rc3.dev5` | Move tenant default-model selections to owner memberships and drop the tenant columns | `tenantDefaultModelsTargetVersion` |
| `v1.0.0-rc3.dev5` | Split compilation queues into `knowledge_compile_docs_backlog` and `knowledge_compile_docs_inflight`, then drop their source columns | `knowledgeCompileQueueTargetVersion`; source-column presence controls copying |
| `v1.0.0-rc3.dev6` | Lock existing dataflow-canvas dataset/document bindings to the canvas latest version (the `pipeline_version_id` columns are added by the version-less step below) | `dslVersionTargetVersion` |
| `v1.0.0-rc3.dev7` | Historical marker for storing references in assistant messages | `conversationReferenceVersion`; current baseline uses the marker and source-table presence to decide whether cleanup is needed |
| `v1.0.0.1` | Backfill resource-owner `user_id` values from `created_by` or `tenant_id` | `resourceUserIDMigrationTargetVersion` |
| `v1.0.0.2` | Normalize legacy Extractor / TitleChunker / TokenChunker params in `knowledgebase`, `document`, `user_canvas`, and `user_canvas_version` | `ingestionLegacyConfigTargetVersion` |
| `v1.0.0.6` | Restore live drafts for agent sessions and remove automatic draft snapshots and earlier checkpoint DSL storage | `agentSessionVersionTargetVersion` |
| `v1.0.0.7` | Delete legacy V1 `license` rows so the Go admin can decode or recreate the license | `licenseV1CleanupTargetVersion` |
| `v1.0.0.8` | Confirm remaining `license` rows use the current V2 format and preserve them | `licenseV2PreservedTargetVersion` |
| `v1.0.0.9` (EE, `mysql_migration.enterprise.superuser_provider.version`) | Clear `tenant_id` and `user_id` on model providers belonging to superusers | `superuserModelProviderScopeTargetVersion` |
| Unversioned | Preserve the precision of existing MySQL `datetime` columns during `AutoMigrate` | Stored column type checked on each run; no version marker |
| Unversioned | Classify provable historical channel conversations as `chat_channel` | `MigrateChatChannelConversations` repairs raw-name chat rows during the historical baseline without advancing `database_version`; `RepairChatChannelConversation` repairs historical chat and agent sessions on authorized channel access |
| `000001`          | Delete the historical `mysql_migration.database.version` setting                                             | Highest applied `database_version.id` is below `1` |
| `000002` | Preserve identity snapshots in `sync_logs` and fill existing rows from surviving resources | Explicit migration runner |
| `000004` | Normalize stored PDF `parser_config` setups (`parse_method` engine token + `layout_recognizer` instance) | Explicit migration runner |
| `000006` | Normalize stored image `parser_config` setups (`ocr_enabled` switch, `parse_method` engine token, `layout_recognizer`, `image_vision_model_id`) | Explicit migration runner |
| `000007` | Record the source documents for dataset-version pages in Enterprise | Explicit migration runner (no-op in OSS) |
| `000008` | Normalize stored XiaomiOCR PDF selections onto `parse_method` and `layout_recognizer` | Explicit migration runner |
| `000009` | Add nullable turn snapshots to chat messages | Explicit migration runner, column presence |
| `000010` | Create turn and operation receipts with request and execution ownership indexes | Explicit migration runner, table and index presence |
| `000011` | Add `sync_logs.fetch_retry_set`, the retry set a run hands to the next sync task | Explicit migration runner, column presence |
| Unversioned | Fence connector publication, completion and pruning with `config_revision` | Historical DAO connector migration, column presence |
| `000012` | Add the zero-copy source columns on `document`, `file`, `connector` and `connector2kb` | Explicit migration runner |
| `000013` | Backfill `document.source_dir` from `document.source_locator` for mirrored documents | Explicit migration runner |
| `000014` (EE, no-op in OSS) | Clear `tenant_id` on system-role `role_default_model` rows and convert composite `model@instance@provider#tenant` `model_id` values to `tenant_model.id` UUIDs; ambiguous or unresolved references are left untouched | Explicit migration runner |
| `000015` | Repair owner defaults, dataset embedding IDs and Extractor selections in dataset and document configs | Explicit migration runner |
| `000016` | Normalize remaining legacy model references, including recognized JSON fields | Explicit migration runner |

The two tenant model steps are cumulative: a database at `v0.26.0` still runs the `v0.27.2` step, and a database at or above `v0.27.2` runs neither. The enterprise-only `v1.0.0.9` superuser provider step runs after the `user_id` backfill in `migratePermissions` (`v1.0.0-rc3.dev4`) and is tracked by its own marker, so a database already past the shared backfill still runs the clearing step once.

The `dev1`–`dev4` permission entries below describe the development history. They are consolidated into the current `migratePermissions` body targeting `dev4`; they are not four independent migration functions. The two `dev5` changes run in the order listed above and share the database version marker. A `dev5` marker alone does not prove that the compilation queue columns have been removed.

---

## v0.26.0

### Schema changes

| Object                  | Change                                                                                                                                                                   |
|-------------------------|--------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `system_settings`       | Created if missing, so the version marker can be written before `AutoMigrate` reaches the table.                                                                         |
| `tenant_model_provider` | Created if missing. Columns: `id` (PK, varchar 32), `provider_name`, `tenant_id`, base timestamps. Unique index `idx_tenant_provider_unique (tenant_id, provider_name)`. |
| `tenant_model_instance` | Created if missing. Columns: `id` (PK), `instance_name`, `provider_id`, `api_key`, `status`, `extra`, base timestamps.                                                   |
| `tenant_model`          | Created if missing. Columns: `id` (PK), `model_name`, `provider_id`, `instance_id`, `model_type`, `status`, `extra`, base timestamps.                                    |

The three tables are created only when the legacy `tenant_llm` table exists and the target table does not, mirroring the `CREATE TABLE IF NOT EXISTS` the Python stages run. Existing tables are never altered by this step: `tenant_model.model_type` deliberately keeps the text shape the Python migration left behind so the `v1.0.0-rc1` merge can still read the legacy model names.

### Data migration

| Table                                         | Change                                                                                                                                                                                                                                                                                                                                                                                                                                 |
|-----------------------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `tenant_model_provider`                       | One row per distinct `(tenant_id, llm_factory)` in `tenant_llm`; `provider_name` takes the factory name.                                                                                                                                                                                                                                                                                                                               |
| `tenant_model_instance`                       | One row per `(tenant_id, llm_factory)`, carrying the first `api_key` after deduplication; `instance_name` defaults to `default`.                                                                                                                                                                                                                                                                                                       |
| `tenant_model`                                | Rows derived from `tenant_llm`: `model_type` is written as an integer bitmask, only groups whose merged status is `active` are kept, and `provider_id` / `instance_id` point at the rows created above. Bits: `chat=1`, `embedding=2`, `asr`/`speech2text=4`, `vision`/`image2text=8`, `rerank=16`, `tts=32`, `ocr=64`.                                                                                                                |
| `tenant`, `knowledgebase`, `dialog`, `memory` | Stored model ids are rewritten from `<model>@<provider>` to `<model>@default@<provider>`: `tenant.llm_id / embd_id / asr_id / img2txt_id / rerank_id / tts_id / ocr_id`, `knowledgebase.embd_id`, `dialog.llm_id / rerank_id`, `memory.embd_id / llm_id`, plus the same keys nested inside `parser_config` and `prompt_config` JSON (`llm_id`, `embd_id`, `embedding_model`, `rerank_id`, `asr_id`, `img2txt_id`, `tts_id`, `ocr_id`). |

On success the step writes `v0.26.0` into the version marker.

---

## v0.27.2

### Schema changes

| Table           | Change                                                                                                                                                                        |
|-----------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `tenant_model`  | `model_type` is converted from the legacy text representation to the integer bitmask (see the data migration below). Once the column is an integer the conversion is a no-op. |
| `tenant`        | Adds `tenant_llm_id`, `tenant_embd_id`, `tenant_asr_id`, `tenant_img2txt_id`, `tenant_rerank_id`, `tenant_tts_id`, `tenant_ocr_id` — each `varchar(32) NULL`.                 |
| `knowledgebase` | Adds `tenant_embd_id` — `varchar(32) NULL`.                                                                                                                                   |
| `dialog`        | Adds `tenant_llm_id`, `tenant_rerank_id` — `varchar(32) NULL`.                                                                                                                |
| `memory`        | Adds `tenant_embd_id`, `tenant_llm_id` — `varchar(32) NULL`.                                                                                                                  |

The `tenant_*_id` columns are added only when missing, and are skipped entirely when any of `tenant_model`, `tenant_model_provider`, `tenant_model_instance` is absent.

### Data migration

| Table                                         | Change                                                                                                                                                                                                                                                                                                          |
|-----------------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `tenant_model`                                | **Seeding:** the models declared in `conf/llm_factories.json` are inserted for every provider/instance created by the `v0.26.0` step. When a `(provider_id, instance_id, model_name)` row already exists, the declared factory bits are OR-ed into its `model_type` instead of a second row being inserted.     |
| `tenant_model`                                | **Type merge:** rows sharing `(provider_id, instance_id, model_name)` collapse into a single row whose `model_type` is the OR of the contributing bits. Bits that only ever appeared on `unsupported` rows are dropped, and groups whose merged status is not `active` are dropped.                             |
| `tenant`, `knowledgebase`, `dialog`, `memory` | Each `tenant_*_id` column receives the ID of the unique matching model for the tenant, provider, instance, name and type. An omitted instance means `default`. The model and instance must both be active. |

On success the step writes `v0.27.2` into the version marker.

---

## v1.0.0-rc1

For upgrades from versions older than `v1.0.0-rc1`, the baseline reads the
`message` and `reference` payloads from `conversation` and `api_4_conversation`.
It inserts directly into `conversation_message` and `api_4_conversation_message`
with references stored on the corresponding assistant rows. Message positions
come from their array indexes. References follow assistant order after the first
user message. A saved inline reference object takes precedence over the matching
parent entry.

The backfill checks which payload columns exist on each parent table. It reads
up to 100 conversations in ID order and writes each batch in one transaction.
On retry, the query excludes conversations with existing message rows or rows
in a historical reference table before fetching their payloads. The parent
tables retain the original payload columns. The baseline records `v1.0.0-rc1`
after both parent tables have been processed.

---

## v1.0.0-rc2

Converts saved Python v0.27.2 ingestion settings into the component-scoped configuration consumed by Go. After conversion, the existing dataset cleanup removes the retired `raptor` and `graphrag` sections.

### Data migration

| Table | Change |
|-------|--------|
| `knowledgebase`, `document` | Move supported top-level Parser, Chunker, Tokenizer and Extractor settings onto the corresponding pipeline component nodes. |
| `knowledgebase` | The existing cleanup deletes top-level `raptor` and `graphrag` sections, preserving other settings. |

The conversion covers parser engines and model references, PDF pages, MinerU method/language, TCADP options, spreadsheet column configuration, supported chunk sizes and delimiters, overlap, media context, parent/child settings, filename embedding weight, keywords, questions and metadata. Fields are converted only where the selected component supports them. Settings without a Go consumer are dropped with table/row/field warnings; tags are left untouched, and early Go node formats are normalized by the later `v1.0.0.2` step.

Execution details:

- Component conversion reads each table in id-ordered batches of 256, each batch in its own transaction. Changed rows are updated once by the conversion; unchanged rows retain their original bytes. The existing dataset cleanup performs its own subsequent scan.
- Each row's `parser_id` determines the builtin component targets. Parser/Chunker/Tokenizer conversion leaves custom pipeline rows and unsupported parser IDs untouched. Extractor conversion can also target existing Extractor nodes in custom pipeline configs.
- Saved Mistral OCR model references such as `mistral-ocr-latest@default@Mistral OCR` move from `layout_recognize` to the Parser's `pdf.layout_recognizer`, preserving the full reference.
- Existing component values win, except that dataset-level modular metadata transport remains authoritative under the current service contract.
- SQL `NULL`, empty strings and JSON `null` are left untouched. Invalid JSON, unsupported metadata schemas and unsupported engine selections stop migration with table/row context. A failed batch rolls back; earlier committed batches can be rerun safely. See [Parser-config conversion failures](./upgrade_from_v1_to_later_releases.md#parser-config-conversion-failures) for recovery instructions.
- The marker advances only after both table conversions and the existing dataset cleanup succeed. If neither table exists, the marker is left unchanged.

On success the migration records `v1.0.0-rc2`. Databases already marked `v1.0.0-rc2` or later skip conversion. This includes databases marked by the earlier cleanup-only implementation: that marker does not prove their ingestion settings were converted. The later `v1.0.0.2` step re-runs the flat-key conversion and normalizes the node-level shapes for those databases.

---

## v1.0.0-rc3.dev1

### Permission schema and ownership

The initial permission migration introduced these changes, now retained in the cumulative `migratePermissions` implementation:

| Table | Schema and data change |
|-------|------------------------|
| `user_tenant` | Makes `invited_by` nullable (MySQL `ALGORITHM=INPLACE`, one-time, full-table-copy level), preserves the stored `status varchar(1)` with no DB default on upgraded databases instead of widening it, and adds unique index `idx_user_tenant_user_tenant (user_id, tenant_id)`. New installs still use the declared `varchar(16) DEFAULT '1'`. |
| `tenant_model_provider` | Adds `user_id varchar(32)` and fills missing or empty owners from `tenant_id`. |
| `api_token` | Adds nullable `user_id varchar(32)` and fills missing or empty owners from `tenant_id`. |
| `user_canvas` | Adds nullable `tenant_id varchar(32)` and fills missing or empty tenant IDs from `user_id`. |
| `tenant` | Adds `invite_enabled` with default `false` and nullable `role_id`. |

Before `AutoMigrate` creates the membership unique index, `migrateUserTenantDuplicates` merges duplicate `(user_id, tenant_id)` memberships. It retains the preferred joined membership using role and timestamp ordering, remaps references in existing `group_info`, `group_member`, `department_member`, and `permission` tables, and deletes the duplicates. This schema-checked preparation runs independently of the version marker.

The ownership backfills preserve non-empty values. They run after schema creation through `migratePermissions`, which currently records `dev4` after its cumulative work succeeds.

---

## v1.0.0-rc3.dev2

No standalone community schema or data migration for `dev2` is defined in this checkout. The community permission target moved directly from `dev1` to `dev3`; `dev2` is exercised as an existing database version in the permission migration tests. Upgrading from a `dev2` marker runs the cumulative permission migration targeting `dev4`.

Enterprise permission work is supplied through `permissionDataModelsEE` and `migratePermissionDataEE`. This community checkout provides empty/no-op implementations, so it does not define enterprise-only `dev2` changes.

---

## v1.0.0-rc3.dev3

### Tenant roles and provider ownership

| Table or migration | Change |
|--------------------|--------|
| `user` | Adds nullable, indexed `role_id` for user role assignment. |
| `tenant_model_provider` | Replaces uniqueness on `(provider_name, tenant_id)` with `idx_tenant_provider_user_unique (provider_name, tenant_id, user_id)`, allowing different users in one tenant to own providers with the same name. |
| `migratePermissions` | Invokes the enterprise permission hook before checking the shared version marker, so a completed community migration cannot suppress enterprise data work. Enterprise implementations can use their own marker through the marker-specific read/write helpers. |

Provider index reconciliation is implemented in [tenant_model_provider_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/tenant_model_provider_migration.go). It checks existing indexes by column set, creates the replacement before dropping old two-column unique indexes, and runs independently of the permission version gate. Enterprise system-setting initialization also runs after the migration/server schema setup; it is a no-op in this community checkout.

---

## v1.0.0-rc3.dev4

### Legacy tenant invitations

`migrateLegacyTenantInvitationStatuses`, called by `migratePermissions`, rewrites `user_tenant` rows whose role is `invite` and whose status is joined (`'1'`) or SQL `NULL`. The resulting role is an empty string and status is invited (`'2'`). Other memberships remain unchanged.

This step adds no separate schema object. `permissionMigrationTargetVersion` is now `v1.0.0-rc3.dev4`; success records that value after the invitation repair and earlier permission backfills finish. A database already at `dev4` or later skips the shared permission body, while the enterprise hook still runs before that check.

---

## v1.0.0-rc3.dev5

### Tenant default models

Implemented by [tenant_default_models_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/tenant_default_models_migration.go), with target `tenantDefaultModelsTargetVersion` (`v1.0.0-rc3.dev5`).

| Table | Schema and data change |
|-------|------------------------|
| `user_tenant` | Receives the model-selection columns through `AutoMigrate`. Missing or empty selections are filled from the matching `tenant` row only for memberships with role `owner` or `user_id = tenant_id`. Existing selections and other members' settings are preserved. |
| `tenant` | **Destructive:** drops the old model-selection columns after the transactional copy succeeds. |

The columns are `llm_id`, `embd_id`, `asr_id`, `img2txt_id`, `rerank_id`, `tts_id`, `ocr_id`, and `decision_id`, together with their corresponding `tenant_*_id` columns. Copying all columns is transactional; column drops follow and check whether each column still exists, allowing an interrupted run to resume before the marker is advanced.

This version-gated step skips databases already marked `dev5` or later. When either required table is absent, there is no copy or drop, but the step still records its target version. It runs before the queue split, which also targets `dev5`.

### Knowledge compilation queues

Introduced in `v1.0.0-rc3.dev5` and implemented by `migrateKnowledgeCompileQueues` in [knowledge_compile_queue_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/knowledge_compile_queue_migration.go). Each queue is migrated when its source column exists, regardless of `mysql_migration.database.version`. After both queues finish, the step records `knowledgeCompileQueueTargetVersion` (`v1.0.0-rc3.dev5`) in that marker if its current value is older. A newer version is preserved.

| Table | Schema and data change |
|-------|------------------------|
| `knowledge_compile_docs_backlog` | Created by `AutoMigrate`. Each event in `knowledge_compile_docs.backlog_doc_ids` becomes a row with `dataset_id`, `doc_id`, `queue_position`, `event_type`, `variants`, and `task_types`. |
| `knowledge_compile_docs_inflight` | Created by `AutoMigrate` with the same columns; populated from `knowledge_compile_docs.inflight_doc_ids`. |
| `knowledge_compile_docs` | **Destructive:** drops `backlog_doc_ids` and `inflight_doc_ids`, each after its queue has been copied successfully. Dataset scheduling state, leases, progress, and diagnostics remain in this table. |

Both new tables have no `id`, primary key, or unique constraint. A non-unique index on `(dataset_id, queue_position)` supports ordered reads. Migration preserves duplicate events, array order, and routing metadata; `variants` and `task_types` remain JSON arrays stored in longtext columns.

Datasets are read in batches of 100, with each dataset copied in its own transaction. Info-level progress logs identify the queue and batch range, report committed dataset and entry counts and remaining datasets, and record each source-column drop. Entry counts include duplicate events and reset for each queue and migration run. Failed dataset copies roll back and log the dataset and committed progress. Rerunning while services remain stopped replaces copied rows for any source column that still exists, so retries do not duplicate events.

The queue step advances the version marker only after both queue copies and source-column drops succeed. If either queue fails, it leaves the marker at its value on entry; the preceding tenant default-model step may already have recorded `dev5`. The source-column checks and server startup guard therefore remain authoritative for queue migration completion. Databases whose queues were already split also advance to `v1.0.0-rc3.dev5` without copying entries again when their marker is older. The completion log includes the database version and target version.

This migration requires a coordinated service stop:

1. Stop all services that publish or consume compilation events.
2. Run `ragflow_server --migrate --log-level info` to see progress and wait for successful completion of both queues.
3. Restart the services.

Starting a server while either source column remains fails with `knowledge compilation queues need migration`. A database version marker at or above the current release does not bypass this requirement. If migration fails, keep services stopped, resolve the reported error, and rerun `ragflow_server --migrate`.

## v1.0.0-rc3.dev6

Locks every pre-existing dataflow-canvas binding to the latest version of that canvas, so already-configured datasets and documents keep parsing against the version that was current when the upgrade ran (design section 5/B4 sticky snapshot). The `pipeline_version_id` columns it writes are added by the version-less step below; this step only backfills their values and is gated by the `dslVersionTargetVersion` marker.

### Data migration

| Table | Change |
|-------|--------|
| `knowledgebase`, `document` | Rows whose `pipeline_id` points at a `dataflow_canvas` are bound to that canvas latest version (`user_canvas_version` ordered by `create_time DESC`). Bindings to a built-in parser id (no backing `user_canvas`), to a non-dataflow canvas, or to a canvas with no versions are left unbound; a dangling version id is never written. |

Execution details:

- Rows are read in id-ordered batches of 256, each batch in its own transaction, so an interrupted run resumes cleanly.
- The marker advances to `v1.0.0-rc3.dev6` only after both tables are processed. Databases already marked `v1.0.0-rc3.dev6` or later skip the backfill.

On success the step writes `v1.0.0-rc3.dev6` into the version marker.

---

## v1.0.0-rc3.dev7

Adds a nullable `reference` LONGTEXT column to `conversation_message` and
`api_4_conversation_message`. New chat, agent, and channel answers store their
reference object directly on their message row.

Run `ragflow_server --migrate` with writers stopped before starting the new
services. If an earlier upgrade created reference tables, the baseline copies
`conversation_reference` and `api_4_conversation_reference` into the corresponding assistant messages. It
uses `message_position` when present; older array entries follow assistant
order after the first user message, excluding the prologue. Rows are read in
batches of 100 and written in transactions. Reruns preserve reference objects
already stored on messages. References duplicated in message metadata are moved
into the column and removed from metadata, so generation reads avoid that data.

After both message tables are copied successfully, the migration drops
`conversation_reference` and `api_4_conversation_reference`. Automatic schema
creation no longer recreates these tables. Source-table presence triggers copying
and cleanup even if the marker already contains `v1.0.0-rc3.dev7` or a newer version;
a newer marker is preserved.

References without a surviving assistant message are skipped and counted in a
warning. These include references left behind by deleted messages, empty histories,
and unsuccessful turns. They are removed with the source tables and are never
attached to another answer. Invalid JSON or a copy error stops the migration before
either source table is dropped. Resolve the reported issue and rerun it. Completed
batches are safe to retry. A failed table drop can be retried even if the other
source table has already been dropped. The baseline proceeds to the remaining
versioned steps after the conversation migration completes.

Session responses return `reference` within each answer, with no session-level
reference array when `include_reference=true`. Clients must read
`messages[i].reference` (or `message[i].reference` for agent sessions).
`include_reference` and `include_prompt` both default to `false`; omitted fields
are excluded from SQL as well as the response. The UI requests the fields it
displays. Generation history SQL omits
`reference`, `prompt`, `usage`, and `elapsed_ms`; session detail reads request
the fields they display.

---

## v1.0.0.1

### Resource-owner user IDs

`AutoMigrate` adds the `user_id` columns before `migrateResourceUserIDs` runs. The version-gated step fills missing or empty `user_id` values on resource rows so they can be scoped to their effective owner. Existing non-empty `user_id` values are preserved.

| Resource table | Owner source |
|----------------|--------------|
| `chat_channel`, `compilation_template_group`, `compilation_template`, `connector`, `dialog`, `memory`, `mcp_server`, `skill_spaces` | `tenant_id` |
| `file`, `knowledgebase`, `search` | `created_by`; if empty, `tenant_id` |
| `document` | `created_by` |

Tables that do not exist are skipped. If a listed table exists but its `user_id` or owner-source column is missing after `AutoMigrate`, the migration stops with an error. When the source values are empty, the resulting `user_id` remains empty.

The step updates tables individually rather than in one transaction. If a later table fails, completed updates remain and the version marker is not advanced to `v1.0.0.1`; rerunning is safe because only missing or empty `user_id` values are filled. A database already marked `v1.0.0.1` or later skips this backfill.

---

## v1.0.0.2

### Legacy ingestion component parameters

This step closes the compatibility gap left by `v1.0.0-rc2`: it rewrites both the top-level flat keys and the pre-modular keys stored inside component nodes. It also re-runs the flat-key conversion so a database whose marker was written by the earlier cleanup-only implementation is converted even though its marker is already `v1.0.0-rc2.dev1`.

| Table | Change |
|-------|--------|
| `knowledgebase`, `document` | Normalize legacy Extractor keys (`auto_keywords`, `keywords_sys_prompt`, `auto_questions`, `questions_sys_prompt`, `auto_tags`, `tag_file_id`, `enable_summary`, `sys_prompt`, `field_name`, `metadata_config`, `fields`, and the existing metadata transport keys) into the modular `keywords` / `questions` / `tags` / `summary` / `metadata` groups. Normalize TitleChunker `rules` to `levels` and TokenChunker `delimiter_mode: token_size` to `delimiter`. |
| `user_canvas`, `user_canvas_version` | Apply the same normalization to `dsl.components[*].obj.params` and `dsl.graph.nodes[*].data.form`, because custom canvas DSLs are the source of truth for custom pipelines. |

Conversion rules:

- Within a component node, existing modular group fields win over flat values. A top-level `metadata` transport object is authoritative and replaces the node's metadata group; a node `metadata` group wins over `metadata_config`, which wins over the flat `enable_metadata` + field-list form. `metadata` field lists win over `fields`.
- A node's `sys_prompt` follows its `field_name`: `summary`, `keywords`, and `questions` keep the prompt in the matching group; `metadata`, `toc`, and other values have no prompt target and are dropped with a warning.
- An explicit `enable_summary: false` wins over `field_name: summary`; `field_name` values other than `summary`, `keywords`, and `questions` have no target in the current Extractor and are dropped with a warning.
- `delimiter_mode: one` is not changed: it is a separate legacy alias that dispatches TokenChunker to OneChunker.
- Custom canvas rows are updated in both the runtime params and the operator form; unrelated components keep their values.

Execution details:

- Rows are read in id-ordered batches of 256, each batch in its own transaction. Only rows whose params actually change are rewritten.
- `knowledgebase` and `document` rows fail closed: invalid JSON or a malformed supported value stops the step with table/row context. A failed batch rolls back; earlier committed batches can be rerun safely.
- `user_canvas` and `user_canvas_version` rows are user-authored and are not schema-validated on save, so a row whose DSL is not valid JSON or cannot be normalized is logged and skipped instead of blocking the upgrade. The skipped row keeps its legacy shape, which the frontend fallback still reads and re-saves in the modular format; a database write failure still stops the step.
- The step runs after `migrateResourceUserIDs` because its target sorts above `v1.0.0.1`. The marker advances after every table has been processed; a skipped canvas row does not block it. A database already marked `v1.0.0.2` or later skips this step.

On success the migration records `v1.0.0.2`.

#### Skipped canvas rows

A skipped canvas row is left unchanged and the upgrade still completes, so the service starts normally. The row is not retried on later startups because the marker has already advanced. Search the migration log for either message:

```text
Skipping canvas DSL that is not valid JSON
Skipping canvas DSL the migration cannot normalize
```

Both carry `table`, `row_id`, and the underlying `error`.

To convert a skipped row:

1. Open the canvas in the UI and save it. The frontend fallback still reads the legacy keys and writes the modular shape on save.
2. If the canvas cannot be opened, correct the value named in the warning in `user_canvas.dsl` / `user_canvas_version.dsl`, or remove the offending component, then either re-save the canvas or follow step 3 to re-run the step.
3. To make this step retry the row immediately, reset the shared marker to the version before this step and run `ragflow_server --migrate` again:

   ```sql
   UPDATE system_settings SET value = 'v1.0.0.1'
   WHERE name = 'mysql_migration.database.version';
   ```

   The step is idempotent, so rows it already converted are not changed again.

A skipped `user_canvas_version` row is a historical snapshot; the live `user_canvas` row is what the runtime and UI use. Until the row is re-saved or converted, the Go ingestion runtime ignores its legacy flat keys, so the old extractor/chunker settings do not take effect; the frontend fallback still displays them. The skipped row does not block startup.

---

## v1.0.0.6

Sessions with `api_4_conversation.agent_version_id` set to NULL read the current `user_canvas.dsl` on each turn. An explicitly selected version ID continues to select that saved workflow. The migration clears references to previously generated draft snapshots, deletes those version rows, and drops `user_canvas_version.session_snapshot`.

Older layouts can contain `api_4_conversation.dsl` and stored checkpoint workflows. The migration keeps conversation state in `runtime_state`, removes the legacy workflow fields and table, and preserves message rows and explicit version bindings. Run the migration with old server processes stopped.

Paused draft sessions resume with the current draft. If an edit changes the graph expected by the checkpoint, the resume can fail. Explicitly pinned sessions resume with their saved version.

---

## v1.0.0.7 and v1.0.0.8

Older SaaS deployments store a V1 license payload in `license`; `DecodeLicenseV2` fails on its string `version` field. Deployments that already installed a V2 license must keep it. `migrateLegacyLicense` in [license_migration.go](https://github.com/infiniflow/ragflow/blob/main/internal/dao/license_migration.go) therefore has two versioned rules:

- `v1.0.0.7` (`licenseV1CleanupTargetVersion`) applies when at least one row is V1. Those rows are deleted by `DELETE FROM license WHERE id = ?`, and the marker records `v1.0.0.7`.
- `v1.0.0.8` (`licenseV2PreservedTargetVersion`) applies when every row decodes as V2, or when the table is absent or empty. No V2 row is deleted, and the marker advances to `v1.0.0.8`.

Neither rule runs when a payload cannot be classified, which is what an OSS build reports for every row because it carries no license keys. Such a pass deletes nothing and leaves the marker where it was, so the step stays pending and a build that can classify the payloads applies it later.

The two passes are idempotent: a marker already at `v1.0.0.8` or newer skips the migration. A V1-only database is cleaned on the first pass and reaches `v1.0.0.8` on the next startup; a V2 database goes directly to `v1.0.0.8`. The admin generates a new V2 trial license on startup when `license` is empty; install an official V2 license through `POST /system/license` as usual.

Both versions follow `v1.0.0.6`, sort after the latest `saas_v0.26.4-x` tag, and sort before the expected `1.1.0-1-mt` release tag, so upgrades from that branch apply the correct rule once before the new release.

## Version-less steps

These steps are not gated by the version marker. They use schema or data checks to make repeated execution safe. These steps run in the historical baseline during `ragflow_server --migrate`.

MySQL `AutoMigrate` preserves the precision of existing `datetime`,
`datetime(3)`, and `datetime(6)` columns (and the other valid precisions). A
precision difference alone issues no `ALTER TABLE`; changes to defaults,
nullability, or comments retain the stored precision. New tables and columns
still use the model's declared type or the driver's default `datetime(3)`.
Changing a model's precision tag does not change an existing column's precision;
that requires an explicit migration. Manual migrations apply their declared
column definitions.

### Existing MySQL column definitions

For the fields below, MySQL `AutoMigrate` preserves accepted stored types instead
of issuing type normalization DDL. The policy checks the actual table and column
on every run. Missing tables and columns use the fresh MySQL definitions below,
selected by `migrationAwareDialector.DataTypeOf`. Entity declarations and
non-MySQL type mappings are unchanged.

| Fields | Preserved existing type | Preserved SQL default | Fresh MySQL definition |
|--------|------------------------|----------------------|-------------------|
| `tenant.credit` | Signed `INT` or `BIGINT` | Absent or `512` | `INT NOT NULL DEFAULT 512` |
| `file_commit.file_count`, `knowledgebase.chunk_num` | Signed `INT` or `BIGINT` | Absent or `0` | `INT NOT NULL DEFAULT 0` |
| `file.size` | Signed `INT` or `BIGINT` | Absent | `INT NOT NULL`, no SQL default |
| `file.source_type` | `VARCHAR(128)` | Absent | `VARCHAR(128) NOT NULL` |
| `dialog.llm_id` | `VARCHAR(128)` | Absent or empty string; stored `NULL` is also preserved | `VARCHAR(128) NOT NULL` |
| `dialog.prompt_type` | `VARCHAR(16)` | Absent | `VARCHAR(16) NOT NULL DEFAULT 'simple'` |
| `dialog.top_k` | Signed `INT` or `BIGINT` | Absent | `BIGINT` |
| `task.from_page`, `task.priority`, `task.retry_count` | Signed `INT` or `BIGINT` | Absent or `0` | `BIGINT DEFAULT 0` |
| `task.to_page` | Signed `INT` or `BIGINT` | Absent or `100000000` | `BIGINT DEFAULT 100000000` |
| `task.process_duration`, `task.progress` | `FLOAT` or `DOUBLE` | Absent or `0` | `DOUBLE DEFAULT 0` |
| `task.digest` | `TEXT` or `LONGTEXT` | Absent | `LONGTEXT` |
| `chat_channel.status` | Signed `INT` or `BIGINT` | Absent or `1` | `INT NOT NULL DEFAULT 1` |
| `api_4_conversation.tokens`, `round`, `thumb_up` | Signed `INT` or `BIGINT` | Absent or `0` | `INT NOT NULL`, no SQL default |
| `api_4_conversation.errors` | `TEXT` or `LONGTEXT` | Absent | `TEXT`, as declared by the entity |
| `connector.refresh_freq`, `connector.prune_freq` | Signed `INT` or `BIGINT` | Absent or `0` | `BIGINT DEFAULT 0` |
| `connector.timeout_secs` | Signed `INT` or `BIGINT` | Absent or `3600` | `BIGINT DEFAULT 3600` |
| `connector.status` | `VARCHAR(16)` | Absent or `schedule`; stored `NULL` is also preserved | `VARCHAR(16) NOT NULL DEFAULT 'schedule'` |
| `connector2kb.auto_parse` | `VARCHAR(1)` | Absent or `1` | `VARCHAR(1) NOT NULL DEFAULT '1'` |
| `document.thumbnail` | `TEXT` or `LONGTEXT` | Absent | `LONGTEXT`, as declared by the entity |
| `document.token_num`, `document.chunk_num` | Signed `INT` or `BIGINT` | Absent or `0` | `BIGINT DEFAULT 0` |
| `document.progress`, `document.process_duration` | `FLOAT` or `DOUBLE` | Absent or `0` | `DOUBLE DEFAULT 0` |
| `memory.avatar` | `TEXT` or `LONGTEXT` | Absent | `LONGTEXT NULL`, as declared by the entity |
| `memory.memory_type` | Signed `INT` or `BIGINT` | Absent or `1` | `BIGINT DEFAULT 1` |
| `memory.memory_size` | Signed `INT` or `BIGINT` | Absent or `5242880` | `BIGINT NOT NULL DEFAULT 5242880` |
| `memory.temperature` | `FLOAT` or `DOUBLE` | Absent or `0.5` | `DOUBLE NOT NULL DEFAULT 0.5` |
| `sync_logs.task_type` | `VARCHAR(32)` | Absent | `VARCHAR(32) NOT NULL DEFAULT 'sync'` |
| `sync_logs.new_docs_indexed`, `sync_logs.total_docs_indexed`, `sync_logs.docs_removed_from_index`, `sync_logs.error_count` | Signed `INT` or `BIGINT` | Absent or `0` | `BIGINT DEFAULT 0` |
| `search.avatar`, `search.description` | `TEXT` or `LONGTEXT` | Absent | `LONGTEXT NULL`, as declared by the entity |
| `search.tenant_id` | `VARCHAR(32)` | Absent; stored `NULL` is also preserved | `VARCHAR(32) NOT NULL` |
| `compilation_template.config` | `TEXT` or `LONGTEXT` | Absent | `TEXT NOT NULL`, as declared by the entity |
| `compilation_template.is_builtin` | `BOOL` or `TINYINT(1)` | Absent | Boolean `NOT NULL DEFAULT false` |
| `compilation_template.status` | `VARCHAR(1)` | Absent | `VARCHAR(1) DEFAULT '1'` |
| `compilation_template_group.status` | `VARCHAR(1)` | Absent | `VARCHAR(1) DEFAULT '1'` |
| `group_info.owner_id`, `group_info.tenant_id`, `group_member.member_id`, `group_member.group_id` (enterprise) | `VARCHAR(32)` | Absent; stored `NULL` is also preserved | `VARCHAR(32) NOT NULL` |
| `permission.tenant_id`, `permission.resource_type` (enterprise) | `VARCHAR(32)` | Absent; stored `NULL` is also preserved | `VARCHAR(32) NOT NULL` |
| `permission.resource_id` (enterprise) | `VARCHAR(32)` or `VARCHAR(255)` | Absent | `VARCHAR(255)`, as declared by the entity |
| `billing_pricepoint.consuming_point_amount` (enterprise) | Signed `INT` or `BIGINT` | Absent or `0` | `BIGINT NOT NULL DEFAULT 0` |
| `billing_payment_order.customer_id` (enterprise) | `VARCHAR(255)` | Absent | `VARCHAR(255) NOT NULL DEFAULT ''` |
| `billing_payment_order.payment_type`, `billing_payment_order.payment_status` (enterprise) | `VARCHAR(32)` or `VARCHAR(255)` | Absent | `VARCHAR(32)`, payment_status `NOT NULL` |
| `billing_product.priority` (enterprise) | Signed `INT` or `BIGINT` | Absent or `0` | `INT NOT NULL`, no SQL default |
| `billing_product.version` (enterprise) | Signed `INT` or `BIGINT` | Absent | `INT NOT NULL`, no SQL default |
| `user.login_channel` | `VARCHAR(191)` or `VARCHAR(255)` | Absent or empty string | `VARCHAR(255) NULL` |
| `billing_product.task_priority`, `product_type` (enterprise) | `VARCHAR(255)` or `LONGTEXT` | Absent or empty string | `VARCHAR(255) NOT NULL` |
| `canvas_template.avatar` | `TEXT` or `LONGTEXT` | Absent or empty string | `LONGTEXT NULL`, as declared by the entity |
| `tenant_llm.api_key` | `TEXT` or `LONGTEXT` | Absent or empty string | `TEXT NULL`, as declared by the entity |
| `canvas_template.canvas_category` | `VARCHAR(32)` | Absent | `VARCHAR(32) NOT NULL DEFAULT 'agent_canvas'` |
| `user_canvas.avatar`, `user_canvas_version.description` | `TEXT` or `LONGTEXT` | Absent | `LONGTEXT NULL`, as declared by the entity |
| `user_canvas_version.release` | `BOOL` or `TINYINT(1)` | Absent or `0`; stored `NULL` is also preserved | Boolean `NOT NULL DEFAULT false` |
| `user_canvas.canvas_category` | `VARCHAR(32)` | Absent or `agent_canvas`; stored `NULL` is also preserved | `VARCHAR(32) NOT NULL DEFAULT 'agent_canvas'` |
| `billing_subscription.plan_name`, `billing_subscription.customer_id`, `billing_subscription.subscription_id`, `billing_subscription.subscription_status` (enterprise) | `VARCHAR(255)` | Absent | `VARCHAR(255) NOT NULL`, with the declared defaults (`'trial'` or `''`) |
| `billing_subscription.status` (enterprise) | `VARCHAR(16)` or `VARCHAR(255)` | Absent; stored `NOT NULL` is also preserved | `VARCHAR(16) NULL` |
| `billing_point_account.consumed_plan_points`, `billing_point_account.addon_purchased_points`, `billing_point_account.consumed_addon_points`, `billing_point_account.held_points` (enterprise) | Signed `INT` or `BIGINT` | Absent or `0` | `BIGINT NOT NULL DEFAULT 0` |
| `billing_point_ledger.source` (enterprise) | `VARCHAR(16)` | Absent | `VARCHAR(16) NOT NULL DEFAULT 'plan'` |
| `billing_point_hold.plan_points`, `billing_point_hold.addon_points` (enterprise) | Signed `INT` or `BIGINT` | Absent or `0` | `BIGINT NOT NULL DEFAULT 0` |
| `billing_point_hold.status` (enterprise) | `VARCHAR(32)` | Absent | `VARCHAR(32) NOT NULL DEFAULT 'held'` |
| `file_commit.message` | `VARCHAR(512)` or `VARCHAR(1024)` | Absent or empty string | `VARCHAR(512) NOT NULL DEFAULT ''` |

Accepted integer types may include a display width. Existing numeric columns
retain their `NULL` or `NOT NULL` setting; this step neither backfills stored
NULLs nor tightens nullable columns. New MySQL numeric columns are `NOT NULL`.
For nonnumeric columns, nullability normally follows the model, as shown in the
fresh MySQL definitions. `connector.status`, `dialog.llm_id`, `search.tenant_id`,
`user_canvas.canvas_category`, and `user_canvas_version.release` are explicit
exceptions: older releases stored them as nullable while the Go models declare
`NOT NULL`, so the stored nullability is preserved to avoid a table rebuild.
The enterprise-only `group_info.owner_id`, `group_info.tenant_id`,
`group_member.member_id`, and `group_member.group_id` follow the same rule, as
do `permission.tenant_id`, `permission.resource_type`,
`billing_payment_order.payment_type`, and `billing_subscription.status` (the
last two are nullable in Go but `NOT NULL` on disk).

`tenant_model.model_type` is the one deliberate type change in this batch: the
`v1.0.0-rc1` migration already rewrites the legacy model names into bitmask
integers before `AutoMigrate` runs, so GORM converts `VARCHAR(32)` to `INT`
exactly once on upgrade and converges silently afterwards. It is not covered by
the preservation policy above.

Preserved `INT` columns retain their signed 32-bit capacity, including the upper
limit of 2,147,483,647. Preserved VARCHAR and TEXT columns retain their storage
limits as well.

An absent SQL default remains absent even when the Go model declares a default
for application inserts. Other defaults outside the listed forms follow normal
migration handling. Type preservation applies independently: a necessary ALTER
for another attribute still retains a supported existing type, including
`BIGINT`, `LONGTEXT`, and `VARCHAR(255)`. The policy does not reverse earlier
migrations. Unsupported types and unrelated columns follow normal migration
handling, and required index and other schema changes still run.

The earlier manual type migration also preserves nullable
`tenant_llm.api_key LONGTEXT`, so it cannot narrow the column before
`AutoMigrate` inspects it. Matching nullable `TEXT` is already a no-op. The
separate required widening of `tenant_model_instance.api_key` is unchanged.

### Schema changes

| Table                                                                                      | Change                                                                                                                                                                                                                                                                                                                                        |
|--------------------------------------------------------------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `tenant_llm`                                                                               | Composite primary key `(tenant_id, llm_factory, llm_name)` is replaced by a surrogate auto-increment `id`; the legacy uniqueness is preserved by a unique index on the old key columns.                                                                                                                                                       |
| `task`, `document`                                                                         | `process_duation` renamed to `process_duration`.                                                                                                                                                                                                                                                                                              |
| `user`                                                                                     | Unique index on `email`.                                                                                                                                                                                                                                                                                                                      |
| `user`                                                                                     | Restores `DEFAULT 1` on the legacy `role_id` column when it exists without a default. Older Go releases declared the field without a default, so GORM removed the stored default while keeping the column `NOT NULL` and user creation failed with MySQL Error 1364. Fresh installs have no `role_id` column and are untouched; `SET DEFAULT` is metadata-only. |
| `ingestion_task`                                                                           | Unique index on `document_id`.                                                                                                                                                                                                                                                                                                                |
| `knowledgebase`                                                                            | Adds the `VIRTUAL` generated column `name_ci` (`LOWER(name)` for `status='1'` rows, `NULL` otherwise) and the unique index `idx_kb_tenant_name_ci (tenant_id, name_ci)`, so soft-deleted rows never block name reuse.                                                                                                                         |
| `user_canvas`                                                                              | Unique index `(user_id, canvas_category, title)`.                                                                                                                                                                                                                                                                                             |
| `pipeline_operation_log`                                                                   | Adds `run_count int NULL`, `pipeline_version_id varchar(32) NULL` (the concrete dataflow canvas version a run executed), and the index `idx_pipeline_operation_log_document_run`. Existing `run_count int` columns are preserved instead of being widened to `bigint` by GORM, so the ADD COLUMN is not followed by a whole-table-copy MODIFY. |
| `pipeline_operation_log`                                                                   | Widens `pipeline_title` from `varchar(32)` to `varchar(255)` so it can store the `user_canvas.title` snapshot. Only a narrower column is altered, so rerunning `--migrate` is a no-op.                                                                                                                                                         |
| `tenant`                                                                                   | Widens `name` from `varchar(100)` to `varchar(128)` to match the shared short-name limit. Only a narrower column is altered, so rerunning `--migrate` is a no-op.                                                                                                                                                                              |
| `user_tenant`, `dialog`, `knowledgebase`, `memory`, `skill_search_configs`                 | Widens the `tenant_*id` model-reference columns (`tenant_llm_id`, `tenant_embd_id`, `tenant_asr_id`, `tenant_img2txt_id`, `tenant_rerank_id`, `tenant_tts_id`, `tenant_ocr_id`, `tenant_decision_id`) from `varchar(32)` to `varchar(35)` so they can store a `gp-<group_id>` model group reference. Only a narrower column is altered, so rerunning `--migrate` is a no-op. The type repair on the same columns converges directly to `varchar(35)` as well, so startup never narrows them back. |
| `ingestion_task`                                                                           | Adds `pipeline_log_id varchar(32) NULL`.                                                                                                                                                                                                                                                                                                      |
| `ingestion_task_log`                                                                       | Adds `pipeline_log_id varchar(32) NULL`, `event_type tinyint NOT NULL DEFAULT 4`, and the index `idx_ingestion_task_log_pipeline_id`.                                                                                                                                                                                                         |
| `dialog`, `tenant_llm`, `api_token`, `canvas_template`, `system_settings`, `knowledgebase` | Column types converged to the Peewee models, for example `tenant_llm.api_key text`, `api_token.dialog_id varchar(32)`, `canvas_template.title` / `description` nullable longtext, `system_settings.value text NOT NULL`, `knowledgebase.raptor_task_finish_at` / `mindmap_task_finish_at` datetime. `dialog.top_k` is left to AutoMigrate: its Go field is `int64`, which the MySQL driver maps to `bigint` by width, so holding it at `int` here only made the two owners rewrite the column on every startup. |
| `conversation`, `api_4_conversation`                                                       | Index `idx_<table>_dialog_updated (dialog_id, update_time, id)` for conversation list queries.                                                                                                                                                                                                                                                |
| `knowledgebase` | Adds `pipeline_version_id varchar(32) NULL` (dataflow canvas version binding; design section 5/B4). |
| `document` | Adds `pipeline_version_id varchar(32) NULL` (inherits the dataset pinned version at upload; design section 5). |
| `user_canvas_version` | Adds `alias varchar(255) NULL` (free-text version alias for the version list filter; design A2/F1). |
| `document` | Adds `source_locator longtext NULL`, `source_revision varchar(64) NULL` and `source_dir longtext NULL`: the address of a document whose bytes stay at a zero-copy source, its cheap change token, and the folder part of that address (longtext because a relative path has no length bound). NULL keeps the historical meaning "RAGFlow holds the copy at `location`", so no row is rewritten and every existing document keeps reading from object storage. |
| `file` | Adds `source_identity longtext NULL` and `source_locator longtext NULL`: the identity and current path of a mirrored file/folder row (longtext because the path-based identity includes the relative path, which has no length bound). NULL for every row RAGFlow owns. |
| `connector` | Adds `root_identity varchar(512) NOT NULL DEFAULT ''` (the volume a filesystem source lives on, so a different disk mounted at the same path is detected instead of silently re-pointing the index; 512 accommodates UNC share identities) and `source_state varchar(16) NOT NULL DEFAULT ''` (last observed availability: `unreachable`, `replaced`, or empty). Both are empty for every other source. |
| `connector2kb` | Adds `import_mode varchar(16) NOT NULL DEFAULT 'copy'`: `reference` keeps source bytes in place. The default keeps every existing binding on the copy path. |

`tenant_llm`, `llm` and `llm_factories` are no longer registered in
`autoMigrateModels()`, so fresh installs do not create them and existing tables
are neither converged nor dropped. Their entity definitions and the unused DAO
accessors have been removed as well. The `HasTable`-guarded manual migrations
(primary-key repair, tenant-model backfill and the `max_tokens` backfill) still
read `tenant_llm` when the table exists; they use string table names, and the
tests that seed the historical table use a minimal local schema.

`migrateColumnWidths` performs the width changes above. It reads
`ColumnTypes().Length()` and only issues `ALTER COLUMN` when the current width is
below the target. On MySQL with `utf8mb4`, each widening is a one-time,
full-table-copy level DDL, but the algorithm differs:

| Column | Change | MySQL algorithm |
|--------|--------|-----------------|
| `pipeline_operation_log.pipeline_title` | `varchar(32)` → `varchar(255)` | `COPY` — crosses the 1-byte/2-byte length-prefix boundary |
| `tenant.name` | `varchar(100)` → `varchar(128)` | `INPLACE` — stays in the 2-byte-prefix range |

Run `ragflow_server --migrate` in a maintenance window and confirm free disk
space. The existing `pipeline_title` index is preserved. Column specs that target
the same table are combined into one ALTER, so the tenant model-id widening and
the later removal of its legacy columns each rebuild `tenant` only once.

### Data changes

| Table                     | Change                                                                                                                                                                                                                                                                                                                                                         |
|---------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `knowledgebase`, `dialog` | `parser_config` entries stored under the legacy key `TokenChunker:SixApplesFall` are rewritten to `GeneralChunker:SixApplesFall`. Values already stored under the new key win; `TokenChunker`-only fields (`delimiter_mode`, `outputs`) are dropped, and a legacy `delimiter` becomes `delimiters`. `delimiter` is discarded when `delimiters` already exists. |
| `connector` | When `RAGFLOW_CONNECTOR_KEY` is set, a plaintext `config["credentials"]` value is encrypted to an `enc:v1:` string (AES-256-GCM). Rows that are already encrypted and rows whose `config` is not valid JSON are left unchanged. Without the key, the step changes nothing. |
