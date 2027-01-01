# 3. Message delivery and retries

## Status

Accepted, 2026-12-27. Changed the same day, with the owner's approval: an outage no longer uses up retries. Changed 2026-12-30: a lookup of details that gets a permanent answer stops, see ADR 18, and a matched release that is already saved is not fetched again. Changed 2026-12-31: a retry that fails because the database is not available no longer uses up a retry, and a scrape job whose end was never reported is shown as failed. Changed 2027-01-01, with the owner's approval: a message that is too large uses up retries. Changed the same day: a panic no longer stops the service.

## Context

`releases` and `legacy-albums` messages must never be lost, and a bad message must not block the ones behind it. Many lookups fail at first, because MusicBrainz may not list new music yet and allows about one request per second. The same scraped entry is published again by every daily scrape, with the same ID, and the legacy import can be run again.

At first, an outage of `music-metadata` counted as a failed retry. One outage escalated 267 items, and they stayed escalated after it ended.

The consumer first read all its topics through one Kafka client. A client fetches many messages at once and fetches no more from that broker until they are used up, so a backlog in one topic held up the others until all of it was done.

## Decision

- An offset is committed only after the message's database transaction. A commit that fails is tried again while its topic has no new message, for one topic per 5 seconds, so that it does not hold up other work. A message can therefore arrive twice, and is skipped if its ID is already in `new_music`, `legacy_albums` or `pending_items`.
- A message that cannot be resolved or saved becomes a pending item, and its offset is committed. It is retried from the database 3 times, 5 minutes apart, and then escalated. An admin's retry gives it 3 new tries. Only a failure to store anything at all holds up the partition.
- A lookup that fails with `UNAVAILABLE` or `DEADLINE_EXCEEDED` is an outage and does not count as a retry. The item is tried again after 5 minutes, without a limit. The attempt is recorded only if its error differs from the last one, and an item keeps its newest 100 attempts, because an outage with varying errors would otherwise add rows without end.
- A retry that cannot be saved because of a lost or refused database connection, a database shutdown, a full disk, a deadlock or a serialization failure is treated in the same way. Other database errors count as a retry, including a canceled query.
- `RESOURCE_EXHAUSTED` counts as a retry. Here it means that a message is over the gRPC size limit, which does not get better by waiting.
- After an outage, the connection to `music-metadata` is tried again at most about 6 seconds apart. The gRPC default of up to 2 minutes would fail calls long after it is back.
- After the match, a release that is already in the catalog is not fetched from `music-metadata`, because saving it again would change nothing. If it is deleted before the message is saved, the message becomes a pending item and its retry fetches the release.
- A panic while a message is looked up or saved is an error like any other, so the message becomes a pending item and its retries count. A panic while a message is decoded makes it malformed, and a scrape job that panics is skipped. A panic in a retry or a background lookup is logged, and the worker goes on. A panic while the worker looks for an earlier copy of a message or stores a pending item is tried again every 5 seconds and holds up everything else the worker does, as a failure to store does.
- Lookups happen outside transactions. A retry claims its item by moving `next_retry_at` 3 minutes ahead, and saves only if that claim still stands. A crashed instance's item becomes due again, and an item resolved by hand meanwhile is left alone.
- A malformed message is kept as an escalated item marked `malformed`. Its key is not used to skip later messages. A key that Postgres cannot store as text makes a message malformed. If Postgres cannot store the payload as JSON, it is kept in `raw_base64`.
- Each topic has its own Kafka client, all in one consumer group. Each instance does one thing at a time: one message from each topic, then one due retry, then one item from each queue of background lookups.
- `scrape-jobs` messages are saved by job ID. A `started` message never changes a finished job, except to add its start time. The newest 500 jobs are kept. A malformed one is logged and skipped, and never becomes a pending item.
- The scraper runs one job at a time and reports its end once. The API therefore shows a `started` job as failed if there is a newer job or if it started more than 24 hours ago. The row is not changed, so an end that arrives later still counts.

## Consequences

- An entry scraped again while its item is pending, escalated or dismissed does not trigger another lookup.
- When the same entry is scraped again, its link, date and label are not updated.
- Items that arrive during an outage of `music-metadata` are imported within about 5 minutes of its end, plus the time the lookups take.
- An item whose lookup always ends in one of the outage errors is never escalated. It stays `retrying`, with the error in its attempts.
- Artist details arrive shortly after the release. An artist whose lookup fails for a temporary reason is tried again after an hour, without a limit.
