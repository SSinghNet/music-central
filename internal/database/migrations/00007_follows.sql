-- +goose Up
CREATE TABLE follows (
    follower_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    followed_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (follower_id, followed_id),
    CHECK (follower_id <> followed_id)
);

CREATE INDEX follows_following_idx ON follows (follower_id, created_at DESC, followed_id DESC);
CREATE INDEX follows_followers_idx ON follows (followed_id, created_at DESC, follower_id DESC);
CREATE INDEX reviews_user_created_idx ON reviews (user_id, created_at DESC, id DESC);
CREATE INDEX lists_user_created_idx ON lists (user_id, created_at DESC, id DESC);
DROP INDEX lists_user_idx;

-- +goose Down
CREATE INDEX lists_user_idx ON lists (user_id);
DROP INDEX lists_user_created_idx, reviews_user_created_idx;
DROP TABLE follows;
