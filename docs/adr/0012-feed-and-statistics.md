# 12. Statistics are worked out when read

## Status

Accepted, 2026-12-27. The feed was removed on 2026-12-30, because the owner asked for it.

## Context

Everyone can see statistics about a user's reviews. Listened marks are private.

Users can follow others. Until 2026-12-30 they also had a feed of what those users review and list.

## Decision

- Statistics use reviews only, so they give away no listened marks. The year is that of the review's creation, in UTC.

## Consequences

- `ListFeed` stays in `music-contracts`, because published packages get no breaking changes. `GET /v1/me/feed` answers 501.
- Users can still follow each other, and everyone sees who follows whom.
- The indexes on reviews and lists by user and creation, which the feed used, stay.
