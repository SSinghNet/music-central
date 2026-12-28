# 8. A review counts as listened

## Status

Accepted, 2026-12-27.

## Context

Users mark releases as listened to by hand. The owner decided that a release with a review should be assumed to be listened to. Reviews already exist, and more come from the old site.

## Decision

- A release counts as listened to by a user who marked it or reviewed it.
- This is worked out when it is read. A review does not add a mark, so existing and imported reviews count without a backfill.
- The time is that of the mark if there is one, and otherwise when the review was created.

## Consequences

- Removing the mark of a reviewed release leaves it listened to. `reviewed` in `ListListened` tells clients which rows these are.
- Deleting a review leaves the mark if there is one. Otherwise the release no longer counts as listened to.
