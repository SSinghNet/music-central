-- +goose Up
CREATE TABLE login_attempts (
    username text PRIMARY KEY,
    attempts integer NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE INDEX login_attempts_expires_idx ON login_attempts (expires_at);

-- +goose Down
DROP TABLE login_attempts;
