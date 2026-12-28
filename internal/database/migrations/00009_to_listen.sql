-- +goose Up
CREATE TABLE to_listen (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    release_id uuid NOT NULL REFERENCES releases ON DELETE CASCADE,
    saved_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, release_id)
);

CREATE INDEX to_listen_release_idx ON to_listen (release_id);
CREATE INDEX to_listen_user_idx ON to_listen (user_id, saved_at DESC, release_id DESC);

-- +goose Down
DROP TABLE to_listen;
