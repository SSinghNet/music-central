# music-central

Go service that owns the music catalog, reviews and lists.

The design is in `docs/music-central.md` in the parent `music-platform` repo. Read it before building or changing anything here. The proto and generated code are in the `music-contracts` repo, in `music.central.v1`.

This repo is public. Never commit passwords, keys or tokens.

- `cmd/server`: startup and shutdown
- `cmd/seed`: adds test data to an empty database
- `internal/database/migrations`, `internal/database/queries`: the schema and every SQL query
- `internal/database/db`: generated from them by `sqlc`. Never edit it by hand
- `internal/store`: turns rows into API messages, and saves releases from `music-metadata`
- `internal/resolve`: matches a release and fetches it from `music-metadata`
- `internal/ingest`: consumes Kafka, retries pending items, completes them, fetches artist details, record labels and their details, and saves scrape jobs. See ADRs 3 and 16
- `internal/priority`: marks calls to `music-metadata` as background work. Imports and image copying use it. Calls made for a person must not
- `internal/account`, `internal/catalog`, `internal/library`, `internal/admin`: one per API service
- `internal/social`: follows, the feed and statistics. See ADR 12
- `internal/spotify`: links Spotify and fetches plays, which must never be stored or logged. See ADR 5
- `internal/images`: stores covers, artist photos and profile pictures in S3, and copies them from their sources. See ADRs 6 and 15
- `internal/auth`: passwords, tokens and access rules, which come from the contract
- `internal/apitest`: runs the whole API over HTTP against a copy of the test data

Put SQL only in the query files. Then run `sqlc generate`. Add a query to `internal/database/lookups.go` only if it finds rows by ID. See ADR 19.

## Commands

```sh
go tool -modfile=tools/go.mod sqlc generate
go build ./...
go vet ./...
./check-sql.sh
export TEST_DATABASE_URL='postgres://music:music@localhost:5432/music?sslmode=disable'
export TEST_S3_ENDPOINT=http://localhost:7070 TEST_S3_ACCESS_KEY_ID=music TEST_S3_SECRET_ACCESS_KEY=music-secret
go test -race ./...
```

Without `TEST_DATABASE_URL`, the database and API tests are skipped. Without `TEST_S3_ENDPOINT`, the image tests are skipped.

## Comments and decisions

- Write no comments in code. Generated code in `internal/database/db` and the `-- name:` lines in query files are exempt. This includes doc comments, TODOs and commented-out code. The only exceptions are functional directives such as `//go:build` and generated markers such as `// indirect` in `go.mod`.
- Use names and tests to make code clear. Check Go code with `grep -rnE '(^|[[:space:]])//|/\*' --include='*.go' .`, which should print nothing but directives.
- Record why a decision was made in `docs/adr/NNNN-title.md`, with Status, Context, Decision and Consequences. Write one only for a real decision.
- Never invent a reason. If the reason is not in the code, history or an ADR, ask.
- Read the relevant ADRs before changing behaviour they cover.
