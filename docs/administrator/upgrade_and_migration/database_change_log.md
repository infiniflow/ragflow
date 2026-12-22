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
| `000020` | Add memory pipeline columns and consolidation table | Explicit migration runner |
| `000021` | Retired mistaken dataset availability reservation | Existing ledger rows retained |
| `000022` | Retired mistaken dataset expiry reservation | Existing ledger rows retained |
| `000023` | Bind generated file-manager folders to datasets | Explicit migration runner |
| `000025` | Add compilation template lifecycle columns | Explicit migration runner |
| `000026` | Add ontology schema | Explicit migration runner |
| `000027` | Reserve external directory synchronization schema | Community no-op |

Version 23 binds dataset folders; version 20 is the upstream memory schema
prerequisite. The mistaken community no-ops at 21–22 are retired without deleting
ledger rows or reusing their IDs. Deploy a cumulative build retaining all other
previously applied migrations: missing IDs are filled only when its maximum registered
version is at least the database maximum. A lower-version artifact is rejected.
`--not-check-database` bypasses startup validation only; it does not run migrations.
The feature branches may merge in either order, but this does not make swapping
standalone feature artifacts in either order a supported upgrade.

Migration 16 converts exact legacy composite model references to existing model
IDs when matching is unambiguous. Unmatched/malformed values remain unchanged.

Dataset availability and recipient expiry tables belong to an EE-only migration
at a fresh ID, not community no-op reservations 21–22. This ensures existing
no-op ledger rows cannot suppress EE table creation. No tables or ledger rows
are deleted by retiring the community registrations.

Migration 23 adds nullable `file.dataset_id` and binds generated roots only when
independent provenance identifies a dataset without conflicting document links.
Unresolved folders remain unbound; existing community listing rules can still
return them. Shared roots and independent library originals retain their access
contract. No document link alone transfers a library folder into dataset ownership.

Migration 20 adds the memory pipeline schema to initialized databases. Its
upgrade fixture records completed steps 0–19, so the missing-ID runner applies
only the schema work still pending. Bot execution settings belong to a separate
feature and must not reuse this upstream version.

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

## Correcting merged migration collisions

Compilation lifecycle, ontology, and directory synchronization previously collided
with dataset IDs 21 and 22. They now use 25, 26, and 27; dataset ID 23
remains unchanged and 24 is reserved for the separate bot feature. The mistaken
dataset no-op registrations at 21–22 are retired, not reused. The migration
bodies are unchanged. The checker permits exact renames only when the base
contains different migrations sharing an ID; normal history remains immutable.

Before upgrading a deployment that applied a colliding build, back up the database
and inspect `database_version` summaries against the schema. This source correction
does not reinterpret or rewrite ambiguous existing ledger entries.
