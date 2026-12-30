# 19. Reused query plans

## Status

Accepted, 2026-12-30. Changes the part of ADR 13 about `plan_cache_mode`.

## Context

ADR 13 makes Postgres plan every query for its values, which the filtered lists and searches need. A load test showed that simple lookups paid for it too: planning the summaries of 24 releases took about as long as reading them.

Every query was measured on 50,000 releases, 489,000 tracks and 80,000 artists, and on a real catalog of 755 releases. With a reused plan, a page of releases took 114 ms instead of 6 ms, and the releases of a tag 191 ms instead of 5 ms. Lookups by ID were faster with one.

Two ways to do this with one pool were rejected:

- `plan_cache_mode = auto` lets Postgres choose. It expects 10 IDs in a list, so after a few calls with one ID it kept planning the lookups again.
- `auto` with unnamed statements for the lists keeps their plans, but Postgres then parses them each time. That made most lists and searches 0.1 to 0.5 ms slower.

## Decision

- `database.Open` opens two pools and shares the connections between them, half each. The main one keeps `force_custom_plan`. The other uses `force_generic_plan`, so each connection plans a lookup once.
- `internal/database/lookups.go` names the queries that go to the second pool: those that find rows by ID or by a list of IDs. Every other query uses the main pool, so a query that is not listed gets a plan for its values. Transactions use only the main pool.
- The pool is chosen from the name that `sqlc` puts at the start of each query, so the calling code does not change.
- The tags of one release have their own query. The plan for a list of releases reads all tags, which was slower for one release.
- A `plan_cache_mode` in `DATABASE_URL` applies to both pools.

## Consequences

- At 50,000 releases, the summaries of 24 releases take 1.2 ms instead of 1.9 ms, one release 0.7 ms instead of 1.3 ms, and most other lookups 5 to 60% less. None of the measured lookups got slower, except the tags of a list that holds a single release, by about 0.1 ms.
- With 755 releases and 20 requests at a time, the API answered 710 requests a second instead of 610, and Postgres used 5.8 ms of processor time for each instead of 8.8 ms. At 50,000 releases the lists and searches take most of the time, and the gain was within the noise.
- Lists, searches and transactions have 8 connections instead of 16. When more than 8 slow searches run at once, lists wait longer: with 12 searches for one letter at 50,000 releases, the slowest 1% of requests took 0.4 s instead of 0.06 s. Giving the lookups only 4 connections made the API slower than before. `pool_max_conns` raises both halves.
- With `pool_max_conns=1`, two connections are used, because each pool needs one.
- Tests check that the lists and searches get a plan for their values, that no lookup has a filter or a page, and that the reused plan of every lookup uses indexes.
