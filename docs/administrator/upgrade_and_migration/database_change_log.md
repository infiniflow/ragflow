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
| `000020` | Bot execution access settings (separate PR) | Not registered by this dataset-only build |
| `000021` | Create enterprise dataset availability settings | Explicit migration runner; community no-op |
| `000022` | Create enterprise per-user dataset expiry caps | Explicit migration runner; community no-op |
| `000023` | Bind generated file-manager folders to datasets | Explicit migration runner |

Versions 21–23 belong to this dataset build; version 20 is reserved by the
separate bot feature. Deploy a cumulative build retaining every previously
applied migration: missing IDs are filled only when its maximum registered
version is at least the database maximum. A lower-version artifact is rejected.
`--not-check-database` bypasses startup validation only; it does not run migrations.
The feature branches may merge in either order, but this does not make swapping
standalone feature artifacts in either order a supported upgrade.

Migration 16 converts exact legacy composite model references to existing model
IDs when matching is unambiguous. Unmatched/malformed values remain unchanged.

Migrations 21–22 create additive enterprise settings tables. Missing rows retain
online/infinite dataset access under existing grants. General and per-user
expiry combine without deleting content; effective owners retain direct access.

Migration 23 adds nullable `file.dataset_id` and binds generated roots only when
independent provenance identifies a dataset without conflicting document links.
Unresolved folders remain unbound; existing community listing rules can still
return them. Shared roots and independent library originals retain their access
contract. No document link alone transfers a library folder into dataset ownership.

Version 20 is planned here, not registered or recorded by this dataset-only
community build. The separate bot PR registers it as a community no-op and
creates `bot_execution_access` in Enterprise. Missing settings retain existing
execution eligibility; owner-only state preserves keys, grants and history.

These are additive schema changes. An older backend without the corresponding
access policy does not enforce restricted state; binary rollback alone is not
a privacy-preserving recovery. Keep metadata backups before migrations.

File Manager mutations authorize the captured document links and recheck under a
file-row lock before removing the object. New links force a retry instead of
being deleted without authorization. Document cleanup commits per document;
a later storage failure retains the file for retry, but completed document
removals are not rolled back. Object storage and the final metadata commit are
not atomic.

Review follow-up: `remove_kb_ids` remains optional. Omitted removals use the
public replace contract; explicit removals are a scoped delta. Each unlink
commits its document and mapping together. Conversion is synchronous and may
make partial progress before cancellation; retries can clean legacy dangling
links. Mirror folders require source provenance, and dataset deletion retains
ancestor folders needed by surviving shared/local children without relocating
blob buckets. Dataset-managed folder trees cannot be moved through File Manager.
Migration 23 also creates `idx_file_dataset_id`. Already-applied pre-release
migration 23 databases need explicit index verification before rollout; this
review does not migrate a live stack. Large-tenant query-plan/load validation
and cross-replica move races are not claimed by local package checks.
