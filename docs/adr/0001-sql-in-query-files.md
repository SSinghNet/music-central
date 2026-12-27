# 1. SQL lives in query files

## Status

Accepted, 2026-12-27.

## Context

The owner asked for all SQL to be in a separate layer, so that it is easy to audit.

## Decision

- Every query is in a `.sql` file in `internal/database/queries`, one file per subject. The schema is in `internal/database/migrations`.
- `sqlc` checks the queries against the schema and generates `internal/database/db`. Services call only that package.
- Tests may use SQL directly only in `internal/database`.
- `goose` runs the migrations at startup, under a database lock.

## Consequences

- `check-sql.sh` fails in CI if Go code outside that layer runs SQL, and `sqlc diff` fails if the generated code is stale.
- `sqlc` is pinned in `tools/go.mod`, apart from the service's own dependencies.
- Sorting options are `CASE` expressions in SQL, because queries are never built from strings.
- Values reach Postgres only as bound parameters, so input cannot change a query. `check-sql.sh` also rejects SQL built from strings inside the database, and tests send injection attempts to every text field of the API and through Kafka messages.
