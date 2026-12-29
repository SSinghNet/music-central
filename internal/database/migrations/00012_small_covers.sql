-- +goose Up
ALTER TABLE covers
    ADD COLUMN small_key text UNIQUE,
    ADD COLUMN small_due_at timestamptz;

UPDATE covers SET small_due_at = now();

CREATE INDEX covers_small_due_idx ON covers (small_due_at) WHERE small_due_at IS NOT NULL;

-- +goose Down
INSERT INTO unused_images (object_key, delete_after)
SELECT small_key, now() FROM covers WHERE small_key IS NOT NULL;

ALTER TABLE covers DROP COLUMN small_key, DROP COLUMN small_due_at;
