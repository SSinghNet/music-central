# 9. Hand edits of artists outlast lookups

## Status

Accepted, 2026-12-27. Changed 2026-12-28: the owner chose to let admins hand a field back to lookups. Changed 2026-12-30: a lookup that gets a permanent answer stops, see ADR 18.

## Context

An admin can edit a release by hand, and only an update that an admin applies overwrites the edit, because releases are fetched once. Artist details are different. They are fetched after the artist is saved, and again every hour until Wikipedia has answered. Such a lookup would silently undo an edit made in between.

## Decision

- `artists.edited_fields` lists what an admin changed by hand: the name, the sort name, the bio or the photo. Lookups leave those fields alone and still fill in the rest.
- Clearing a field or removing the photo counts as an edit, so a lookup does not bring it back.
- A photo set by hand has the author, license and links that the admin gives, or none.
- `ResetArtistFields` takes fields off that list and makes the artist due for a lookup. A text stays until the lookup replaces it. A photo set by hand is removed at once, because a lookup that finds no photo would leave it.

## Consequences

- A reset or a photo set by hand also clears the failure it replaces.
- After a reset the looked-up value appears only once `music-metadata` has answered. Only artists credited on a release are looked up.
- An artist's name on a release is part of that release's credits, so editing the artist does not change it.
