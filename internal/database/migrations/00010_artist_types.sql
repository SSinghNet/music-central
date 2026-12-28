-- +goose Up
ALTER TABLE artists
    ADD COLUMN type text NOT NULL DEFAULT '' CHECK (type IN ('', 'person', 'group', 'orchestra', 'choir', 'character', 'other'));

UPDATE artists SET details_due_at = now() WHERE details_due_at IS NULL AND credited;

-- +goose Down
ALTER TABLE artists DROP COLUMN type;
