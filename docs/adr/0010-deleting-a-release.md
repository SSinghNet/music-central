# 10. Deleting a release

## Status

Accepted, 2026-12-27.

## Context

An admin can delete a release. Users' reviews, listened marks and list entries point at releases, and must not be lost with one. The scraper publishes the same entry again every day, and an entry is skipped only if its ID is still stored (ADR 3). Deleting the release's mentions with it would bring the release back the next day.

## Decision

- A release with reviews, listened marks, list entries or open pending items other than a missing cover is not deleted. The error counts them.
- The mentions of a deleted release become dismissed pending items, with the text of the release and the mention. A mention that was a pending item before keeps its original text.
- An album from the old site stays in `legacy_albums` without a release, so importing it again skips it.

## Consequences

- An admin can undo an unwanted deletion of new music by restoring the dismissed items and resolving them.
- An entry with a new ID, for example from another site, still adds the release again.
