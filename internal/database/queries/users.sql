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

-- name: PasswordHash :one
SELECT password_hash FROM users WHERE id = @id;

-- name: GetUser :one
SELECT id, username, display_name, bio, picture_key, admin, disabled, created_at FROM users WHERE id = @id;

-- name: UserIDByUsername :one
SELECT id FROM users WHERE lower(username) = lower(@username);

-- name: UsersByID :many
SELECT id, username, display_name, picture_key FROM users WHERE id = ANY(@ids::uuid[]);

-- name: ListUsers :many
SELECT id, username, display_name, bio, picture_key, admin, disabled, created_at, (count(*) OVER ())::integer AS total
FROM users
ORDER BY username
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
    disabled = coalesce(sqlc.narg(disabled), disabled)
WHERE id = @id;

-- name: SetPasswordHash :exec
UPDATE users SET password_hash = @password_hash WHERE id = @id;
