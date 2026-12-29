# 16. Record labels

## Status

Accepted, 2026-12-29.

## Context

The owner wants the record labels of a release shown, and a section for labels. MusicBrainz has labels only on editions, and `music-metadata` returns those of the one edition it picks. An album was already saved from an answer with its labels, but a track is looked up without an edition. Releases saved before this have no labels.

## Decision

- Each label of a release is stored once, in the order MusicBrainz gives. The owner chose to show every label, to keep a sublabel apart from its parent, and to leave out catalog numbers.
- The "[no label]" entry of MusicBrainz is left out.
- `releases.record_labels_due_at` marks a release whose labels still have to be looked up: every release from before this, and every new track, which gets the labels of its release group. The ingest loop does one at a time, as background work, and tries a failed one again after an hour.
- When an admin edits the labels, `releases.record_labels_edited` is set, and the background lookup leaves them alone. An admin can still replace them with those of MusicBrainz in the comparison, as with every other field.
- An admin gives a label by its ID or its name. A name that is known, in any case, means the label with the most releases. A new name adds a label without a MusicBrainz ID.
- The API calls them record labels, because `special_label` already means marks such as "Best New Album".

## Consequences

- The label can be that of a regional edition, see ADR 2 in `music-metadata`.
- A label without releases stays in the database but is not listed or found.
- A label added by hand and the same label from MusicBrainz are two labels.
