-- +goose Up
CREATE TABLE spotify_links (
    user_id uuid PRIMARY KEY REFERENCES users ON DELETE CASCADE,
    id uuid NOT NULL UNIQUE,
    access_token bytea NOT NULL,
    access_token_expires_at timestamptz NOT NULL,
    refresh_token bytea NOT NULL,
    linked_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE listened (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    release_id uuid NOT NULL REFERENCES releases ON DELETE CASCADE,
    marked_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, release_id)
);

CREATE INDEX listened_release_idx ON listened (release_id);
CREATE INDEX listened_user_idx ON listened (user_id, marked_at DESC, release_id DESC);

-- +goose Down
DROP TABLE listened, spotify_links;
