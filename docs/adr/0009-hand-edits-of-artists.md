# 9. Hand edits of artists outlast lookups

## Status

Accepted, 2026-12-27.

## Context

An admin can edit a release by hand, and only an update that an admin applies overwrites the edit, because releases are fetched once. Artist details are different. They are fetched after the artist is saved, and again every hour until Wikipedia has answered. Such a lookup would silently undo an edit made in between.

## Decision

- `artists.edited_fields` lists what an admin changed by hand: the name, the sort name, the bio or the photo. Lookups leave those fields alone and still fill in the rest.
- Clearing a field or removing the photo counts as an edit, so a lookup does not bring it back.
- A photo set by hand has the author, license and links that the admin gives, or none.

## Consequences

- No call returns a field to the looked-up value. The admin has to enter it.
- An artist's name on a release is part of that release's credits, so editing the artist does not change it.
