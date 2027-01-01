-- +goose Up
DELETE FROM spotify_links USING users WHERE users.id = spotify_links.user_id AND users.disabled;

-- +goose Down
SELECT 1;
