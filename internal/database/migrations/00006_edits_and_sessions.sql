-- +goose Up
ALTER TABLE artists
    ADD COLUMN edited_fields text[] NOT NULL DEFAULT '{}' CHECK (edited_fields <@ ARRAY['name', 'sort_name', 'bio', 'image']);

ALTER TABLE refresh_tokens ADD COLUMN created_at timestamptz;
UPDATE refresh_tokens SET created_at = expires_at - interval '30 days';
ALTER TABLE refresh_tokens
    ALTER COLUMN created_at SET DEFAULT now(),
    ALTER COLUMN created_at SET NOT NULL;

-- +goose Down
ALTER TABLE refresh_tokens DROP COLUMN created_at;
ALTER TABLE artists DROP COLUMN edited_fields;
