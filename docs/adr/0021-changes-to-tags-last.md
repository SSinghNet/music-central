# 21. Changes to tags last

## Status

Accepted, 2027-01-01.

## Context

Most tags are genres from MusicBrainz, which arrive as names without an ID. When an admin renamed, merged or deleted such a tag, the next album with that genre brought the old tag back. Applying the metadata comparison did the same. Record labels already keep what an admin did, see ADR 16. The owner decided on 2027-01-01 that a rename, a merge and a deletion of a tag should all last.

## Decision

- `old_tag_names` keeps each name that a tag lost, in lower case, with the tag it leads to. Without a tag, the name was deleted.
- An imported genre with an old name gets the tag it leads to. A deleted one is left out. The comparison uses the same names, so it shows no difference for them and applying it does not bring them back.
- This also holds for the tags of albums from the old site, because importing them is not adding a tag by hand.
- It holds for every tag, not only for those from MusicBrainz. A genre that an admin also adds by hand is stored as added by hand, so the database does not always know where a tag came from.
- An admin who adds a deleted tag to a release by hand brings it back, also for later albums. Typing the old name of a renamed or merged tag finds the tag it leads to, as for record labels.
- A tag that is renamed to an old name takes that name over.
- If a tag is deleted, the old names that led to it are deleted too.
- Saving a release and changing a tag wait for each other, so an album saved at the same moment cannot bring a tag back.

## Consequences

- Tags that were renamed, merged or deleted before this can come back once, because their old names were not kept.
- To use the old name of a renamed tag for a separate tag again, an admin has to rename another tag to it.
- Undoing migration 19 forgets the old names.
