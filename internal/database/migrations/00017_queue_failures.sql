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

CREATE VIEW open_queue_failures AS
SELECT queue, item_id, release_id, artist_id, record_label_id, cover_id, error, failed_at
FROM queue_failures
WHERE CASE queue
    WHEN 'artist_details' THEN EXISTS (
        SELECT 1 FROM artists
        WHERE artists.id = queue_failures.artist_id AND artists.credited
          AND EXISTS (SELECT 1 FROM release_artists WHERE release_artists.artist_id = artists.id))
    WHEN 'label_details' THEN EXISTS (
        SELECT 1 FROM record_labels
        WHERE record_labels.id = queue_failures.record_label_id AND record_labels.musicbrainz_id IS NOT NULL AND record_labels.merged_into IS NULL
          AND EXISTS (SELECT 1 FROM release_record_labels WHERE release_record_labels.record_label_id = record_labels.id))
    ELSE true
END;

ALTER TABLE artists ADD COLUMN image_address_stale boolean NOT NULL DEFAULT false;

ALTER TABLE releases
    ADD COLUMN missing_fields text[] NOT NULL DEFAULT '{}' CHECK (missing_fields <@ ARRAY['description', 'listen_count', 'listener_count']),
    ADD COLUMN details_due_at timestamptz,
    ADD COLUMN details_tries integer NOT NULL DEFAULT 0;

CREATE INDEX releases_details_due_idx ON releases (details_due_at) WHERE details_due_at IS NOT NULL;

UPDATE releases SET cover_art_url = ''
WHERE id IN (SELECT release_id FROM pending_items WHERE kind = 'missing_cover' AND status <> 'resolved');

UPDATE artists SET image_due_at = now(), image_address_stale = true WHERE image_source_url <> '' AND image_key = '' AND image_due_at IS NULL;
UPDATE covers SET small_due_at = now() WHERE small_key IS NULL AND small_due_at IS NULL;

-- +goose Down
UPDATE artists SET details_due_at = now() WHERE id IN (SELECT artist_id FROM queue_failures WHERE queue = 'artist_details');
UPDATE releases SET record_labels_due_at = now() WHERE id IN (SELECT release_id FROM queue_failures WHERE queue = 'release_labels');
UPDATE record_labels SET details_due_at = now() WHERE id IN (SELECT record_label_id FROM queue_failures WHERE queue = 'label_details');
ALTER TABLE releases DROP COLUMN missing_fields, DROP COLUMN details_due_at, DROP COLUMN details_tries;
ALTER TABLE artists DROP COLUMN image_address_stale;
DROP VIEW open_queue_failures;
DROP TABLE queue_failures;
