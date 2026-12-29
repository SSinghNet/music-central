-- +goose Up
ALTER TABLE record_labels
    ADD COLUMN merged_into uuid REFERENCES record_labels (id) CHECK (merged_into <> id),
    ADD COLUMN musicbrainz_name text NOT NULL DEFAULT '',
    ADD COLUMN name_edited boolean NOT NULL DEFAULT false,
    ADD COLUMN country text NOT NULL DEFAULT '',
    ADD COLUMN begin_date partial_date,
    ADD COLUMN end_date partial_date,
    ADD COLUMN ended boolean NOT NULL DEFAULT false,
    ADD COLUMN details_due_at timestamptz DEFAULT now();

UPDATE record_labels SET musicbrainz_name = name WHERE musicbrainz_id IS NOT NULL;

CREATE INDEX record_labels_merged_into_idx ON record_labels (merged_into) WHERE merged_into IS NOT NULL;
CREATE INDEX record_labels_details_due_idx ON record_labels (details_due_at) WHERE details_due_at IS NOT NULL;

DROP INDEX record_labels_added_name_idx;
CREATE UNIQUE INDEX record_labels_added_name_idx ON record_labels (lower(name)) WHERE musicbrainz_id IS NULL AND merged_into IS NULL;

CREATE TABLE record_label_links (
    record_label_id uuid NOT NULL REFERENCES record_labels (id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position > 0),
    type text NOT NULL,
    url text NOT NULL,
    PRIMARY KEY (record_label_id, position)
);

CREATE TABLE record_label_parents (
    record_label_id uuid NOT NULL REFERENCES record_labels (id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position > 0),
    musicbrainz_id uuid NOT NULL,
    name text NOT NULL CHECK (name <> ''),
    PRIMARY KEY (record_label_id, position),
    UNIQUE (record_label_id, musicbrainz_id)
);

-- +goose Down
DROP TABLE record_label_parents;
DROP TABLE record_label_links;
DELETE FROM record_labels WHERE merged_into IS NOT NULL;
DROP INDEX record_labels_added_name_idx;
ALTER TABLE record_labels
    DROP COLUMN merged_into, DROP COLUMN musicbrainz_name, DROP COLUMN name_edited, DROP COLUMN country,
    DROP COLUMN begin_date, DROP COLUMN end_date, DROP COLUMN ended, DROP COLUMN details_due_at;
CREATE UNIQUE INDEX record_labels_added_name_idx ON record_labels (lower(name)) WHERE musicbrainz_id IS NULL;
