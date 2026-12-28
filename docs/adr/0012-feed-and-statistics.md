# 12. The feed and statistics are worked out when read

## Status

Accepted, 2026-12-27.

## Context

Users can follow others and see what they review and list. Everyone can see statistics about a user's reviews. Reviews from the old site keep the dates they had there, and arrive long after them. Listened marks are private.

## Decision

- Nothing is stored for the feed but who follows whom. It is read from reviews and lists, so it is right at once after a follow, an unfollow, a deleted review or an import.
- The feed is ordered by when a review or list was created. Editing one does not bring it back up. A list without items is left out.
- A page of the feed starts after the time and ID of the last entry, not at a number of entries, so new entries do not shift later pages.
- Statistics use reviews only, so they give away no listened marks. The year is that of the review's creation, in UTC.

## Consequences

- Reading the feed looks at the newest entries of every followed user, so it takes longer the more users someone follows. With 300,000 reviews it took about 0.1 seconds for 500 followed users and 0.5 seconds for 2,000.
- An imported review appears in the feed at its old date, not when it was imported.
- A list that gets its first item later appears at the time it was created, which may be on a page already read.
