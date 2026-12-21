# Database migration changes

Run `ragflow_server --migrate` before starting updated services. The explicit
runner applies the historical baseline to a new metadata database and then
numbered migrations in order. Completed steps are recorded in `database_version`.
Initialized databases apply compiled steps missing from `database_version`,
including IDs below the highest recorded version. The authoritative
implementation is `internal/migration/runner.go`.

## Version overview

| Version | Scope | Gate |
| --- | --- | --- |
| `000000` | Historical schema baseline | Uninitialized database |
| `000001`–`000015` | Existing numbered metadata migrations | Explicit migration runner |
| `000016` | Normalize legacy model configuration IDs | Explicit migration runner |
| `000017`–`000019` | Upstream model repair, membership index and memory fact backfill | Explicit migration runner |
| `000020` | Upstream memory pipeline schema | Explicit migration runner |
| `000024` | Create enterprise bot execution access settings | Explicit migration runner; community no-op |
| `000021` | Dataset availability (separate feature) | Not registered by this bot-only build |
| `000022` | Dataset recipient expiry (separate feature) | Not registered by this bot-only build |
| `000023` | Dataset folder identity (separate feature) | Not registered by this bot-only build |

Versions 21–23 belong to the separate dataset feature; bot settings use24.
Upstream owns20 for the memory schema. This build does not register dataset
steps21–23. Successor deployments must retain all previously applied migrations;
use a cumulative build when combining features. The newer-database guard still
rejects artifacts whose maximum version is below the database maximum.
`--not-check-database` bypasses startup validation only, not schema migration.

Migration 16 converts exact legacy composite model references to existing model
IDs when matching is unambiguous. Unmatched/malformed values remain unchanged.

Migrations 21–22 create additive enterprise settings tables. Missing rows retain
online/infinite dataset access under existing grants. General and per-user
expiry combine without deleting content; effective owners retain direct access.

Migration 23 adds nullable `file.dataset_id`, binds unambiguous generated roots
using ownership/name or unique document links, and propagates identity through
nested folders. Shared roots remain available; ambiguous historical synthetic
folders stay hidden with data preserved. Independent library originals retain
their existing access contract.

Migration 24 creates `bot_execution_access` in Enterprise. Missing rows preserve
existing execution eligibility for live saved bots. Turning off access for
others permits only private effective-owner execution; it does not revoke keys,
grants, versions, configuration or history. Ordinary authorization remains
required. Community reserves the version without creating the enterprise table.

These are additive schema changes. An older backend without the corresponding
access policy does not enforce restricted state; binary rollback alone is not
a privacy-preserving recovery. Keep metadata backups before migrations.
