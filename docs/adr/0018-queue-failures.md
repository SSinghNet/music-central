# 18. Failures of background work

## Status

Accepted, 2026-12-30. Changes ADRs 3, 6, 9, 15 and 16.

## Context

The owner wants to see in the admin dashboard what failed in each background queue, and to retry it. Until now only covers had that, as pending items. An artist photo or small cover that could not be made was logged and then counted as done. A lookup of an artist or label that MusicBrainz does not have was repeated every hour without end. A cover was tried again with the same saved address, even if that address was dead. An album saved while Wikipedia or ListenBrainz was unavailable stayed without its description or listening counts.

## Decision

- `queue_failures` has one row for each item that failed for good, with the error and time. It covers artist details, record labels of releases, label details, small covers, artist photos and release details. A deleted item takes its row along.
- `NotFound` and `InvalidArgument` from `music-metadata` are permanent, and the lookup stops. Every other error is tried again after an hour, as before.
- An item with a failure is not due. The failure is cleared when the work succeeds, when an admin retries it, and when an admin replaces what was missing.
- A worker records a failure only if its claim still stands, which it checks by the due time it set. A change made by an admin during the lookup therefore wins.
- Covers stay pending items. An escalated `missing_cover` item is a failed cover, one still being retried counts as waiting or retrying, and a dismissed one is not counted.
- After a permanent failure of a cover, the saved address is forgotten, so the next try asks `music-metadata` for it.
- `releases.missing_fields` lists what an album lacks because a source was unavailable when it was saved. The album is looked up again until those sources have answered. Only the listed fields are filled in. A description that an admin edits, or a field applied from the comparison, comes off the list.
- Migration 17 tries every dropped artist photo again, checks every cover without a small copy once more, and forgets the saved address of covers that are still missing.

## Consequences

- Albums saved incomplete before this cannot be told apart from albums that have no description or listening counts. They count as done and are not looked up again. An admin can fill them in with the comparison.
- If `music-metadata` answers `NotFound` by mistake, the item stays failed until an admin retries it.
- An error that is really permanent but arrives as another code is still tried again every hour.
- A retry tries an item once more. If it fails for good again, it is back on the list with a new time.
