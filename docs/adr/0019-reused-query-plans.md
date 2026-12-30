# 19. Reused query plans

## Status

Accepted, 2026-12-30. Changes the part of ADR 13 about `plan_cache_mode`.

## Context

ADR 13 makes Postgres plan every query for its values, which the filtered lists and searches need. A load test showed that simple lookups paid for it too: planning the summaries of 24 releases took about as long as reading them.

Every query was measured on 50,000 releases, 489,000 tracks and 80,000 artists, and on a real catalog of 755 releases. With a reused plan, a page of releases took 114 ms instead of 6 ms, and the releases of a tag 191 ms instead of 5 ms. Lookups by ID were faster with one.

Three other ways were rejected:

- `plan_cache_mode = auto` lets Postgres choose. It expects 10 IDs in a list, so after a few calls with one ID it kept planning the lookups again.
- `auto` with unnamed statements for the lists keeps their plans, but Postgres then parses them each time. That made most lists and searches 0.1 to 0.5 ms slower.
- Two pools that share the 16 connections, 8 each, leave lists and searches with half of what they had. With 12 searches for one letter running at once on 50,000 releases, the slowest 1% of other requests took about 0.4 s instead of 0.06 s, and half as many were answered.

## Decision

- `database.Open` opens two pools. The main one keeps `force_custom_plan` and its size: 16 connections, one per CPU core if that is more, or `pool_max_conns`. The other uses `force_generic_plan`, so each connection plans a lookup once, and has up to half as many connections on top. That makes 24 by default.
- Both keep the defaults of `pgx`: each starts with one connection, opens more when they are needed, and closes those that were idle for 30 minutes.
- `internal/database/lookups.go` names the queries that go to the second pool: those that find rows by ID or by a list of IDs. Every other query uses the main pool, so a query that is not listed gets a plan for its values. Transactions use only the main pool.
- The pool is chosen from the name that `sqlc` puts at the start of each query, so the calling code does not change.
- The tags of one release have their own query. The plan for a list of releases reads all tags, which was slower for one release.
- A `plan_cache_mode` in `DATABASE_URL` applies to both pools.

## Consequences

- At 50,000 releases, the summaries of 24 releases take 1.2 ms instead of 1.9 ms, one release 0.7 ms instead of 1.3 ms, and most other lookups 5 to 60% less. None of the measured lookups got slower, except the tags of a list that holds a single release, by about 0.1 ms.
- With 755 releases, the API answered about 780 requests a second instead of 700 with 20 at a time, and 730 instead of 600 with 50 at a time. Postgres used 5.6 ms of processor time for each instead of 8.2 ms. At 50,000 releases the lists and searches take most of the time, and the gain was within the noise.
- Slow searches do not hold up other requests more than before. With 12 searches for one letter running at once on 50,000 releases, the slowest 1% of other requests took 0.05 to 0.07 s, against 0.05 to 0.08 s before.
- Under full load on 50,000 releases, Postgres used 150 MB for its connections at most, instead of 120 MB, next to its shared 128 MB. Two servers under full load with a backup running used 49 connections and 255 MB, which together with the shared memory stayed under the limit of 512 MB.
- Postgres allows 100 connections, 3 of them only for a superuser. Two servers, as during a deploy, a migration and a backup fit. Four servers under full load are the most that fit. Beyond that, requests fail instead of waiting, because a pool that may still grow does not wait for a free connection.
- With `pool_max_conns=1`, two connections are used, because each pool needs one.
- Tests check that the lists and searches get a plan for their values, that no lookup has a filter or a page, and that the reused plan of every lookup uses indexes.
