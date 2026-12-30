-- +goose Up
CREATE INDEX reviews_created_idx ON reviews (created_at DESC, id DESC);

-- +goose Down
DROP INDEX reviews_created_idx;
