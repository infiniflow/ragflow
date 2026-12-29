# Metadata database migrations

Startup compares the highest applied ID in `database_version` with the
highest migration ID in the binary. Standalone startup applies pending
migrations before launching services. Use `ragflow_server --migrate` to
apply migrations separately or before starting individual services. Stop
application writers and use the same database configuration for migration
and startup. ID 0 records completion of the historical schema and data
migrations in `internal/dao`. The baseline runs through `legacy.go` and uses
the existing DAO model list for AutoMigrate.

Each numbered migration belongs in `vNNNNNN_description.go`. Use a version greater
than every existing migration and register one step in its `init` function.
Go compiles the migration and keeps its source filename in the binary's
function metadata. At startup, the file's `init` calls `register`, which
reads the caller filename with `runtime.Caller(1)` and parses the six digits.
For example, `v000042_add_index.go` registers ID 42. The largest registered
ID becomes `appDatabaseVersion`.

An enterprise migration uses `vNNNNNN_description_ee.go` with the `ee` build tag
and a matching `vNNNNNN_description_ee_stub.go` with `!ee` in OSS. The no-op
reserves the same ID without applying the schema change. Each build registers
that ID once. Reserve IDs in OSS before allocating subsequent migrations so
synchronization cannot reuse a number for a different operation.

Even a no-op records its ID in `database_version`. After a version 31 upgrade,
a version 30 binary rejects that database on normal startup. Back up the
metadata database before upgrading and stop all writers. To roll back, restore
the matching backup before restarting the older binaries. The serving flag
`--not-check-database` does not downgrade metadata or affect `--migrate`.

Keep the schema definitions used by each step local to the migration. Treat
shipped versions as immutable. For an exceptional, explicitly reviewed change
to migration history, use the `skip-database-migration-check` PR label.
Make each step safe to retry because a database can commit a schema change
before the runner records the version.
A multi-statement data change should use a transaction where supported.

## Rules for large data migrations

- Design for tables with millions of rows. Select only the columns the
  migration needs, read in bounded batches, and paginate by a stable indexed
  key where possible. Keep memory use bounded by the batch size.
- Report progress during long-running steps. Use `progress.FindInBatches`
  for GORM reads or `progress.TrackRows` for custom loops. Advance the
  processed count after each batch completes. The migration runner logs
  progress every 30 seconds, including the table and processed and total row
  counts when available.
- Return database write errors so the migration stops and can be retried.
- Log routine row skips at debug level. Examples include rows that are already
  migrated, require no changes, or fall outside the migration's scope. Use
  aggregate counts in progress or completion logs to keep runs over millions
  of rows readable.

## Examples

The files prefixed `sample_` show common changes. They compile with the
`migration_examples` build tag and leave the production version unchanged.
To adapt one, copy it to a versioned filename, remove the example build tag,
and add the registration shown beside the example. Keep the edition build
tag for the community stub.

The edition-specific historical schema hooks stay in `internal/dao`.
