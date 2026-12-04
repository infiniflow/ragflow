# Metadata database migrations

Run `ragflow_server --migrate` with application writers stopped and use the
same configuration for the migration command and the server. Normal startup
compares the highest applied ID in `database_version` with the highest
migration ID in the binary. ID 0 records completion of the historical
schema and data migrations, including the frozen AutoMigrate models in
`legacy/snapshot`.

The next migration belongs in `v000001_description.go`. Use a version greater
than every existing migration and register one step in its `init` function.
The runner gets the ID from the filename in the compiled binary. An
enterprise migration uses `vNNNNNN_description_ee.go` with the `ee` build tag
and a matching `vNNNNNN_description_ee_stub.go` with `!ee`. Each edition
registers that ID once.

Keep the schema definitions used by each step local to the migration. Treat
shipped versions as immutable. Make each step safe to retry because a
database can commit a schema change before the runner records the version.
A multi-statement data change should use a transaction where supported.

The files prefixed `sample_` show common changes. They compile with the
`migration_examples` build tag and leave the production version unchanged.
To adapt one, copy it to a versioned filename, remove the example build tag,
and add the registration shown beside the example. Keep the edition build
tag for the community stub.

The edition-specific historical schema hooks are in `legacy/stub.go` in
the community build. Keep their enterprise implementations and baseline
model definitions in the corresponding legacy package downstream.
