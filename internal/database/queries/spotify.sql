-- name: SpotifyLink :one
SELECT id, linked_at FROM spotify_links WHERE user_id = @user_id;

-- name: SpotifyAccessToken :one
SELECT access_token, access_token_expires_at FROM spotify_links WHERE user_id = @user_id;

-- name: LockSpotifyLink :one
SELECT access_token, access_token_expires_at, refresh_token FROM spotify_links WHERE user_id = @user_id FOR UPDATE;

-- name: PutSpotifyLink :exec
INSERT INTO spotify_links (user_id, id, access_token, access_token_expires_at, refresh_token)
SELECT users.id, @id, @access_token, @access_token_expires_at, @refresh_token FROM users WHERE users.id = @user_id AND NOT users.disabled FOR SHARE
ON CONFLICT (user_id) DO UPDATE
SET id = excluded.id, access_token = excluded.access_token, access_token_expires_at = excluded.access_token_expires_at,
    refresh_token = excluded.refresh_token, linked_at = now();

-- name: UpdateSpotifyTokens :exec
UPDATE spotify_links
SET access_token = @access_token, access_token_expires_at = @access_token_expires_at, refresh_token = @refresh_token
WHERE user_id = @user_id;

-- name: DeleteSpotifyLink :exec
DELETE FROM spotify_links WHERE user_id = @user_id;
