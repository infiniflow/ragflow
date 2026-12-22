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
and registers itself without a community stub when no shared caller needs it.
Existing reserved IDs retain their `!ee` files. Each compiled ID registers once.
An EE-only migration can raise the database version above the community binary;
switching that database back to an older-version binary is rejected.

Keep the schema definitions used by each step local to the migration. Treat
shipped versions as immutable. Make each step safe to retry because a
database can commit a schema change before the runner records the version.
A multi-statement data change should use a transaction where supported.

The files prefixed `sample_` show common changes. They compile with the
`migration_examples` build tag and leave the production version unchanged.
To adapt one, copy it to a versioned filename, remove the example build tag,
and add the registration shown beside the example. Keep the edition build
tag for the community stub.

The edition-specific historical schema hooks stay in `internal/dao`.
