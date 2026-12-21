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
| `000020` | Create enterprise bot execution access settings | Explicit migration runner; community no-op |
| `000021` | Create enterprise dataset availability settings | Explicit migration runner; community no-op |
| `000022` | Create enterprise per-user dataset expiry caps | Explicit migration runner; community no-op |
| `000023` | Bind generated file-manager folders to datasets | Explicit migration runner |

Versions 21–23 belong to dataset availability; version 20 belongs to bot
execution access. The two feature PRs reserve different numbers and can merge
and deploy in either order. A build registers only migrations whose feature files
it owns; adding the other feature later applies its missing migrations even when
a higher version is already recorded.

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

Migration 20 creates `bot_execution_access` in Enterprise. Missing rows preserve
existing execution eligibility for live saved bots. Turning off access for
others permits only private effective-owner execution; it does not revoke keys,
grants, versions, configuration or history. Ordinary authorization remains
required. Community reserves the version without creating the enterprise table.

These are additive schema changes. An older backend without the corresponding
access policy does not enforce restricted state; binary rollback alone is not
a privacy-preserving recovery. Keep metadata backups before migrations.
