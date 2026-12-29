-- +goose Up
CREATE TABLE user_attempts (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    action text NOT NULL CHECK (action IN ('password_change', 'upload')),
    attempts integer NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, action)
);

-- +goose Down
DROP TABLE user_attempts;
