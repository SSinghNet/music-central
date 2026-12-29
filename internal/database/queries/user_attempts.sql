-- name: CountUserAttempt :one
INSERT INTO user_attempts (user_id, action, attempts, expires_at)
VALUES (@user_id, @action, 1, now() + make_interval(secs => @window_seconds))
ON CONFLICT (user_id, action) DO UPDATE
SET attempts = CASE WHEN user_attempts.expires_at <= now() THEN 1 ELSE least(user_attempts.attempts, 1000000) + 1 END,
    expires_at = CASE WHEN user_attempts.expires_at <= now() THEN excluded.expires_at ELSE user_attempts.expires_at END
RETURNING attempts, extract(epoch FROM expires_at - now())::double precision AS seconds_left;

-- name: ClearPasswordChangeAttempts :exec
DELETE FROM user_attempts WHERE user_id = @user_id AND action = 'password_change';
