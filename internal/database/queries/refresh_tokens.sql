-- name: InsertRefreshToken :exec
INSERT INTO refresh_tokens (token_hash, user_id, session_id, expires_at)
VALUES (@token_hash, @user_id, @session_id, @expires_at);

-- name: LockTokenOwner :one
SELECT id
FROM users
WHERE id = (SELECT refresh_tokens.user_id FROM refresh_tokens WHERE refresh_tokens.token_hash = @token_hash)
FOR NO KEY UPDATE;

-- name: LockValidRefreshToken :one
SELECT refresh_tokens.user_id, refresh_tokens.session_id, (refresh_tokens.used_at IS NOT NULL)::boolean AS used
FROM refresh_tokens
JOIN users ON users.id = refresh_tokens.user_id
WHERE refresh_tokens.token_hash = @token_hash
  AND refresh_tokens.expires_at > now()
  AND NOT users.disabled
FOR UPDATE OF refresh_tokens;

-- name: MarkRefreshTokenUsed :exec
UPDATE refresh_tokens SET used_at = now() WHERE token_hash = @token_hash;

-- name: DeleteSession :exec
DELETE FROM refresh_tokens WHERE session_id = @session_id;

-- name: DeleteSessionByToken :exec
DELETE FROM refresh_tokens
WHERE session_id = (SELECT found.session_id FROM refresh_tokens AS found WHERE found.token_hash = @token_hash);

-- name: DeleteUserSessions :exec
DELETE FROM refresh_tokens WHERE user_id = @user_id;

-- name: DeleteExpiredRefreshTokens :exec
DELETE FROM refresh_tokens WHERE user_id = @user_id AND expires_at < now();

-- name: DeleteExpiredRefreshTokensOfAnyUser :exec
DELETE FROM refresh_tokens
WHERE token_hash IN (SELECT expired.token_hash FROM refresh_tokens AS expired WHERE expired.expires_at < now() LIMIT 100 FOR UPDATE SKIP LOCKED);

-- name: ListSessions :many
SELECT session_id, max(created_at)::timestamptz AS last_used_at, (count(*) OVER ())::integer AS total
FROM refresh_tokens
WHERE user_id = @user_id
GROUP BY session_id
HAVING bool_or(used_at IS NULL AND expires_at > now())
ORDER BY last_used_at DESC, session_id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: DeleteUserSession :execrows
DELETE FROM refresh_tokens WHERE user_id = @user_id AND session_id = @session_id;

-- name: DeleteOtherSessions :one
WITH ended AS (
    DELETE FROM refresh_tokens WHERE user_id = @user_id AND session_id <> @session_id RETURNING session_id, used_at, expires_at
)
SELECT count(DISTINCT session_id) FILTER (WHERE used_at IS NULL AND expires_at > now())::integer FROM ended;
