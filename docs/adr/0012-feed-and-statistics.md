# 12. Statistics are worked out when read

## Status

Accepted, 2026-12-27. The feed was removed on 2026-12-30 and following users on 2026-12-31, because the owner asked for it.

## Context

Everyone can see statistics about a user's reviews. Listened marks are private.

Until 2026-12-31 users could follow others. Until 2026-12-30 they also had a feed of what those users review and list.

## Decision

- Statistics use reviews only, so they give away no listened marks. The year is that of the review's creation, in UTC.

## Consequences

- `ListFeed`, `FollowUser`, `UnfollowUser`, `GetFollowState`, `ListFollowing` and `ListFollowers` stay in `music-contracts`, because published packages get no breaking changes. Their addresses answer 501.
- `follower_count` and `following_count` of a profile stay in the contract for the same reason, and are always 0.
- The `follows` table and its indexes stay, but nothing reads or writes them.
- The indexes on reviews and lists by user and creation, which the feed used, stay.
