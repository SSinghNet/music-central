-- name: CountLoginAttempt :one
INSERT INTO login_attempts (username, attempts, expires_at)
VALUES (@username, 1, now() + make_interval(secs => @window_seconds))
ON CONFLICT (username) DO UPDATE
SET attempts = CASE WHEN login_attempts.expires_at <= now() THEN 1 ELSE least(login_attempts.attempts, 1000000) + 1 END,
    expires_at = CASE WHEN login_attempts.expires_at <= now() THEN excluded.expires_at ELSE login_attempts.expires_at END
RETURNING attempts, extract(epoch FROM expires_at - now())::double precision AS seconds_left;

-- name: DeleteExpiredLoginAttempts :exec
DELETE FROM login_attempts
WHERE username IN (SELECT expired.username FROM login_attempts AS expired WHERE expired.expires_at <= now() LIMIT 100 FOR UPDATE SKIP LOCKED);

-- name: ClearLoginAttempts :exec
DELETE FROM login_attempts WHERE username = (SELECT lower(users.username) FROM users WHERE users.id = @user_id);
