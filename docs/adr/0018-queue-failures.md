# 18. Failures of background work

## Status

Accepted, 2026-12-30. Changes ADRs 3, 6, 9, 15 and 16.

## Context

The owner wants to see in the admin dashboard what failed in each background queue, and to retry it. Until now only covers had that, as pending items. An artist photo or small cover that could not be made was logged and then counted as done. A lookup of an artist or label that MusicBrainz does not have was repeated every hour without end. A cover was tried again with the same saved address, even if that address was dead. An album saved while Wikipedia or ListenBrainz was unavailable stayed without its description or listening counts.

## Decision

- `queue_failures` has one row for each item that failed for good, with the error and time. It covers artist details, record labels of releases, label details, small covers, artist photos and release details. A deleted item takes its row along.
- `NotFound` and `InvalidArgument` from `music-metadata` are permanent, and the lookup stops. So is an answer with another edition than the album has. Every other error is tried again after an hour, as before.
- An item with a failure is not due. The failure is cleared when the work succeeds, when an admin retries it, and when an admin replaces what was missing.
- A worker records a failure only if its claim still stands, which it checks by the due time it set. A change made by an admin during the lookup therefore wins.
- Failures of artist and label details are not counted, listed or retried while no release uses the artist or label, because their lookups do not run either. They come back if a release uses it again.
- Errors are stored without the gRPC code in front, so they can be read in the dashboard.
- Covers stay pending items. An escalated `missing_cover` item is a failed cover, one still being retried counts as waiting or retrying, and a dismissed one is not counted.
- After a permanent failure of a cover, the saved address is forgotten, so the next try asks `music-metadata` for it.
- An admin's retry of a failed artist photo also asks `music-metadata` for the address first. The photo is then tried once, even if the address is the same. If there is no photo any more, nothing is left to do. While the address cannot be looked up, the photo waits and is not a failure. A photo that an admin set or removed meanwhile is left alone.
- `releases.missing_fields` lists what an album lacks because a source was unavailable when it was saved. The album is looked up again until those sources have answered: every hour for the first 5 tries, then once a day, because each try uses MusicBrainz requests. An admin's retry starts with 5 new tries. Only the listed fields are filled in. A description that an admin edits, or a field applied from the comparison, comes off the list.
- Undoing migration 17 makes failed lookups of artists and labels due again, because the older version would take them for done.
- Migration 17 tries every dropped artist photo again, after asking for its address, checks every cover without a small copy once more, and forgets the saved address of covers that are still missing.

## Consequences

- Albums saved incomplete before this cannot be told apart from albums that have no description or listening counts. They count as done and are not looked up again. An admin can fill them in with the comparison.
- If `music-metadata` answers `NotFound` by mistake, the item stays failed until an admin retries it.
- An error that is really permanent but arrives as another code is still tried again every hour.
- After an outage of Wikipedia or ListenBrainz of more than about 5 hours, an album saved during it can take another day to be completed.
- A retry tries an item once more. If it fails for good again, it is back on the list with a new time.
