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
| `000021` | Dataset availability (separate feature) | Not registered by this bot-only build |
| `000022` | Dataset recipient expiry (separate feature) | Not registered by this bot-only build |
| `000023` | Dataset folder identity (separate feature) | Not registered by this bot-only build |

Versions 21–23 belong to the separate dataset feature; this bot-only build
registers migration 20, not 21–23. The branches can merge in either order, but
successor deployments must retain all previously applied migrations. A database
already at 23 requires a cumulative build supporting at least 23; a bot-only
binary ending at 20 is rejected before missing steps are applied.
`--not-check-database` bypasses startup validation only and does not apply
migrations. Keep the newer-database guard rather than deploying a lower-version
artifact over a newer database.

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
