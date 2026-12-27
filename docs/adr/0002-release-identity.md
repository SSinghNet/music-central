# 2. What makes a release unique

## Status

Accepted, 2026-12-27.

## Context

Albums, separate editions and tracks are all releases. The same item can arrive from several sources and must become one release.

## Decision

- An album is unique by MusicBrainz release group and edition. The original has no edition ID, only the release group.
- A track is unique by recording alone, because the same recording can match through different albums.
- The original's release date is the release group's first date. A separate edition uses its own date.

## Consequences

- Charts put a reissue in its own year, as the owner decided.
- An edition that MusicBrainz lists as the original's own pressing can still be stored separately if a title names it.
