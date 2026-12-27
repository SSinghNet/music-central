-- +goose Up
ALTER TABLE releases
    ADD COLUMN cover_art_url text NOT NULL DEFAULT '',
    ADD COLUMN cover_due_at timestamptz DEFAULT now();

CREATE INDEX releases_cover_due_idx ON releases (cover_due_at) WHERE cover_due_at IS NOT NULL;

ALTER TABLE artists
    ADD COLUMN image_source_url text NOT NULL DEFAULT '',
    ADD COLUMN image_due_at timestamptz,
    ADD COLUMN image_author text NOT NULL DEFAULT '',
    ADD COLUMN image_license text NOT NULL DEFAULT '',
    ADD COLUMN image_license_url text NOT NULL DEFAULT '',
    ADD COLUMN image_page_url text NOT NULL DEFAULT '';

CREATE INDEX artists_image_due_idx ON artists (image_due_at) WHERE image_due_at IS NOT NULL;

UPDATE artists SET details_due_at = now() WHERE details_due_at IS NULL;

CREATE TABLE unused_images (
    object_key text PRIMARY KEY,
    delete_after timestamptz NOT NULL
);

CREATE INDEX unused_images_due_idx ON unused_images (delete_after);

-- +goose Down
DROP TABLE unused_images;

ALTER TABLE artists
    DROP COLUMN image_source_url,
    DROP COLUMN image_due_at,
    DROP COLUMN image_author,
    DROP COLUMN image_license,
    DROP COLUMN image_license_url,
    DROP COLUMN image_page_url;

ALTER TABLE releases DROP COLUMN cover_art_url, DROP COLUMN cover_due_at;
