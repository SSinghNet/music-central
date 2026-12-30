-- +goose Up
CREATE TABLE queue_failures (
    queue text NOT NULL CHECK (queue IN ('artist_details', 'release_labels', 'label_details', 'small_covers', 'artist_photos', 'release_details')),
    item_id uuid NOT NULL GENERATED ALWAYS AS (coalesce(release_id, artist_id, record_label_id, cover_id)) STORED,
    release_id uuid REFERENCES releases ON DELETE CASCADE,
    artist_id uuid REFERENCES artists ON DELETE CASCADE,
    record_label_id uuid REFERENCES record_labels ON DELETE CASCADE,
    cover_id uuid REFERENCES covers ON DELETE CASCADE,
    error text NOT NULL,
    failed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (queue, item_id),
    CHECK (num_nonnulls(release_id, artist_id, record_label_id, cover_id) = 1)
);

CREATE INDEX queue_failures_release_idx ON queue_failures (release_id) WHERE release_id IS NOT NULL;
CREATE INDEX queue_failures_artist_idx ON queue_failures (artist_id) WHERE artist_id IS NOT NULL;
CREATE INDEX queue_failures_record_label_idx ON queue_failures (record_label_id) WHERE record_label_id IS NOT NULL;
CREATE INDEX queue_failures_cover_idx ON queue_failures (cover_id) WHERE cover_id IS NOT NULL;

ALTER TABLE releases
    ADD COLUMN missing_fields text[] NOT NULL DEFAULT '{}' CHECK (missing_fields <@ ARRAY['description', 'listen_count', 'listener_count']),
    ADD COLUMN details_due_at timestamptz;

CREATE INDEX releases_details_due_idx ON releases (details_due_at) WHERE details_due_at IS NOT NULL;

UPDATE releases SET cover_art_url = ''
WHERE id IN (SELECT release_id FROM pending_items WHERE kind = 'missing_cover' AND status <> 'resolved');

UPDATE artists SET image_due_at = now() WHERE image_source_url <> '' AND image_key = '' AND image_due_at IS NULL;
UPDATE covers SET small_due_at = now() WHERE small_key IS NULL AND small_due_at IS NULL;

-- +goose Down
ALTER TABLE releases DROP COLUMN missing_fields, DROP COLUMN details_due_at;
DROP TABLE queue_failures;
