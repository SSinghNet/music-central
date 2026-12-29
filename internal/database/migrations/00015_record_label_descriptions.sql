-- +goose Up
ALTER TABLE record_labels
    ADD COLUMN description_text text NOT NULL DEFAULT '',
    ADD COLUMN description_source_url text NOT NULL DEFAULT '',
    ADD COLUMN description_license text NOT NULL DEFAULT '';

UPDATE record_labels SET details_due_at = now() WHERE musicbrainz_id IS NOT NULL AND merged_into IS NULL;

-- +goose Down
ALTER TABLE record_labels
    DROP COLUMN description_text, DROP COLUMN description_source_url, DROP COLUMN description_license;
