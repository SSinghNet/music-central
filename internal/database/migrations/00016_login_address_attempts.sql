-- +goose Up
CREATE TABLE login_address_attempts (
    address text PRIMARY KEY,
    attempts integer NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE INDEX login_address_attempts_expires_idx ON login_address_attempts (expires_at);

-- +goose Down
DROP TABLE login_address_attempts;
