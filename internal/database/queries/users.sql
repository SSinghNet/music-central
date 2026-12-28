-- name: InsertUser :exec
INSERT INTO users (id, username, display_name, bio, password_hash, admin)
VALUES (@id, @username, @display_name, @bio, @password_hash, @admin);

-- name: LockUsers :exec
LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE;

-- name: AdminExists :one
SELECT EXISTS (SELECT 1 FROM users WHERE admin);

-- name: UserExists :one
SELECT EXISTS (SELECT 1 FROM users WHERE id = @id);

-- name: ActiveUserIsAdmin :one
SELECT admin FROM users WHERE id = @id AND NOT disabled;

-- name: ActiveUserCredentials :one
SELECT id, password_hash FROM users WHERE lower(username) = lower(@username) AND NOT disabled;

-- name: LockUserWithPassword :one
SELECT id FROM users WHERE id = @id AND password_hash = @password_hash AND NOT disabled FOR NO KEY UPDATE;

-- name: LockUser :one
SELECT id FROM users WHERE id = @id FOR NO KEY UPDATE;

-- name: PasswordHash :one
SELECT password_hash FROM users WHERE id = @id;

-- name: GetUser :one
SELECT users.id, users.username, users.display_name, users.bio, users.picture_key, users.admin, users.disabled, users.created_at,
       (SELECT count(*) FROM reviews WHERE reviews.user_id = users.id)::integer AS review_count,
       (SELECT count(*) FROM lists WHERE lists.user_id = users.id)::integer AS list_count,
       (SELECT count(*) FROM follows WHERE follows.followed_id = users.id)::integer AS follower_count,
       (SELECT count(*) FROM follows WHERE follows.follower_id = users.id)::integer AS following_count,
       login_attempts.expires_at AS login_blocked_until
FROM users
LEFT JOIN login_attempts
    ON login_attempts.username = lower(users.username) AND login_attempts.attempts >= @most_attempts AND login_attempts.expires_at > now()
WHERE users.id = @id;

-- name: UserIDByUsername :one
SELECT id FROM users WHERE lower(username) = lower(@username);

-- name: UsersByID :many
SELECT id, username, display_name, picture_key FROM users WHERE id = ANY(@ids::uuid[]);

-- name: ListUsers :many
SELECT users.id, users.username, users.display_name, users.bio, users.picture_key, users.admin, users.disabled, users.created_at,
       (SELECT count(*) FROM reviews WHERE reviews.user_id = users.id)::integer AS review_count,
       (SELECT count(*) FROM lists WHERE lists.user_id = users.id)::integer AS list_count,
       (SELECT count(*) FROM follows WHERE follows.followed_id = users.id)::integer AS follower_count,
       (SELECT count(*) FROM follows WHERE follows.follower_id = users.id)::integer AS following_count,
       login_attempts.expires_at AS login_blocked_until,
       (count(*) OVER ())::integer AS total
FROM users
LEFT JOIN login_attempts
    ON login_attempts.username = lower(users.username) AND login_attempts.attempts >= @most_attempts AND login_attempts.expires_at > now()
WHERE cardinality(@patterns::text[]) = 0 OR search_text(users.username || ' ' || users.display_name) LIKE ALL(@patterns::text[])
ORDER BY users.username
LIMIT @row_limit OFFSET @row_offset;

-- name: UpdateProfile :exec
UPDATE users
SET display_name = coalesce(sqlc.narg(display_name), display_name),
    bio = coalesce(sqlc.narg(bio), bio)
WHERE id = @id;

-- name: UpdateUser :execrows
UPDATE users
SET username = coalesce(sqlc.narg(username), username),
    display_name = coalesce(sqlc.narg(display_name), display_name),
    bio = coalesce(sqlc.narg(bio), bio),
    disabled = coalesce(sqlc.narg(disabled), disabled)
WHERE id = @id;

-- name: SetPasswordHash :exec
UPDATE users SET password_hash = @password_hash WHERE id = @id;
