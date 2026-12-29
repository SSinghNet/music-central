-- +goose Up
CREATE TABLE record_labels (
    id uuid PRIMARY KEY,
    musicbrainz_id uuid UNIQUE,
    name text NOT NULL CHECK (name <> ''),
    name_search text NOT NULL GENERATED ALWAYS AS (stored_search_text(name)) STORED
);

CREATE UNIQUE INDEX record_labels_added_name_idx ON record_labels (lower(name)) WHERE musicbrainz_id IS NULL;
CREATE INDEX record_labels_name_search_idx ON record_labels USING gin (name_search gin_trgm_ops);

CREATE TABLE release_record_labels (
    release_id uuid NOT NULL REFERENCES releases (id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position > 0),
    record_label_id uuid NOT NULL REFERENCES record_labels (id),
    PRIMARY KEY (release_id, position),
    UNIQUE (release_id, record_label_id)
);

CREATE INDEX release_record_labels_label_idx ON release_record_labels (record_label_id, release_id);

ALTER TABLE releases
    ADD COLUMN record_labels_due_at timestamptz DEFAULT now(),
    ADD COLUMN record_labels_edited boolean NOT NULL DEFAULT false;

CREATE INDEX releases_record_labels_due_idx ON releases (record_labels_due_at) WHERE record_labels_due_at IS NOT NULL;

-- +goose Down
ALTER TABLE releases DROP COLUMN record_labels_due_at, DROP COLUMN record_labels_edited;
DROP TABLE release_record_labels;
DROP TABLE record_labels;
