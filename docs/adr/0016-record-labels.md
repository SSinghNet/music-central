# 16. Record labels

## Status

Accepted, 2026-12-29. Changed the same day: labels can be renamed and merged, and have details from MusicBrainz and a description from Wikipedia. Changed 2026-12-30: a lookup that gets a permanent answer stops, see ADR 18.

## Context

The owner wants the record labels of a release shown, and a section for labels. MusicBrainz has labels only on editions, and `music-metadata` returns those of the one edition it picks. An album was already saved from an answer with its labels, but a track is looked up without an edition. Releases saved before this have no labels.

## Decision

- Each label of a release is stored once, in the order MusicBrainz gives. The owner chose to show every label, to keep a sublabel apart from its parent, and to leave out catalog numbers.
- The "[no label]" entry of MusicBrainz is left out.
- `releases.record_labels_due_at` marks a release whose labels still have to be looked up: every release from before this, and every new track, which gets the labels of its release group. The ingest loop does one at a time, as background work, and tries one that failed for a temporary reason again after an hour.
- When an admin edits the labels, `releases.record_labels_edited` is set, and the background lookup leaves them alone. An admin can still replace them with those of MusicBrainz in the comparison, as with every other field.
- An admin gives a label by its ID or its name. A name that is known, in any case, means the label with the most releases. A new name adds a label without a MusicBrainz ID.
- The API calls them record labels, because `special_label` already means marks such as "Best New Album".
- A label that an admin renames keeps that name when MusicBrainz is looked up again. The name from MusicBrainz is stored next to it, so an empty name brings it back, and typing it on a release still finds the label.
- Merging moves the releases of a label to another one. The merged label stays in the database without releases and points to the other, so a later lookup, its old address and its old name all lead there. If only the merged label was from MusicBrainz, the other takes over its ID.
- `music-metadata` looks up the country, years, links and owners of a label once, as background work after the record labels of releases. The owners shown are those that MusicBrainz lists with "label ownership" and has not marked as ended. Distributors and the companies behind an imprint are left out.
- The description comes from Wikipedia through the Wikidata link of the label, like the biography of an artist. If Wikipedia cannot be reached, the saved description stays and the label is looked up again after an hour.
- An owner is a link only if it is a label in the catalog with releases.

## Consequences

- The label can be that of a regional edition, see ADR 2 in `music-metadata`.
- A label without releases stays in the database but is not listed or found.
- A label added by hand and the same label from MusicBrainz are two labels until an admin merges them.
- A merge cannot be undone in the app.
- MusicBrainz can list several current owners for one label, and all of them are shown.
- Details are not looked up again after the first complete answer. Migration 15 has every label looked up once more, for its description.
- An admin cannot edit the description of a label.
