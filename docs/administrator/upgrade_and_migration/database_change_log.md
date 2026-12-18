# Database migration changes

Apply schema changes with `ragflow_server --migrate` before starting updated
services. The explicit runner applies the historical baseline to a new metadata
database, then applies numbered migration files in version order. Completed
versions are recorded in `database_version`; initialized databases run only
pending versions. See `internal/migration/runner.go` for the authoritative order.

## Version overview

| Version | Scope | Gate |
| --- | --- | --- |
| `000000` | Historical schema baseline | Uninitialized database |
| `000001`–`000015` | Existing numbered metadata migrations | Explicit migration runner |
| `000016` | Normalize legacy model configuration IDs | Explicit migration runner |
| `000017` | Reserve enterprise bot execution access settings | Explicit migration runner; community no-op |

Migration `000017` creates no community tables and changes no credentials,
permissions, history or bot behavior in OSS. Enterprise creates the additive
`bot_execution_access` table and enforces owner-only private execution when the
owner disables access for others. A missing settings row preserves current
execution eligibility; ordinary resource authorization still applies.
