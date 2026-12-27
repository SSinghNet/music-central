# 3. Message delivery and retries

## Status

Accepted, 2026-12-27.

## Context

`releases` and `legacy-albums` messages must never be lost, and a bad message must not block the ones behind it. Many lookups fail at first, because MusicBrainz may not list new music yet and allows about one request per second. The same scraped entry is published again by every daily scrape, with the same ID, and the legacy import can be run again.

## Decision

- An offset is committed only after the message's database transaction. A message can therefore arrive twice, and is skipped if its ID is already in `new_music`, `legacy_albums` or `pending_items`.
- A message that cannot be resolved or saved becomes a pending item, and its offset is committed. It is retried from the database 3 times, 5 minutes apart, and then escalated. Only a failure to store anything at all holds up the partition.
- Lookups happen outside transactions. A retry claims its item by moving `next_retry_at` 3 minutes ahead, and saves only if that claim still stands. A crashed instance's item becomes due again, and an item resolved by hand meanwhile is left alone.
- A malformed message is kept as an escalated item marked `malformed`. Its key is not used to skip later messages. If Postgres cannot store the payload as JSON, it is kept in `raw_base64`.
- Each instance does one thing at a time: one message, then one due retry, then one artist without details.

## Consequences

- An entry scraped again while its item is pending, escalated or dismissed does not trigger another lookup.
- When the same entry is scraped again, its link, date and label are not updated.
- An outage of `music-metadata` longer than about 15 minutes escalates the items that arrived during it.
- Artist details arrive shortly after the release. A failed artist is tried again after an hour, without a limit.
