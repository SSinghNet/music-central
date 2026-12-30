-- name: CountLoginAddressAttempt :one
INSERT INTO login_address_attempts (address, attempts, expires_at)
VALUES (@address, 1, now() + make_interval(secs => @window_seconds))
ON CONFLICT (address) DO UPDATE
SET attempts = CASE WHEN login_address_attempts.expires_at <= now() THEN 1 ELSE least(login_address_attempts.attempts, 1000000) + 1 END,
    expires_at = CASE WHEN login_address_attempts.expires_at <= now() THEN excluded.expires_at ELSE login_address_attempts.expires_at END
RETURNING attempts, extract(epoch FROM expires_at - now())::double precision AS seconds_left;

-- name: ForgiveLoginAddressAttempt :exec
UPDATE login_address_attempts SET attempts = greatest(attempts - 1, 0) WHERE address = @address;

-- name: DeleteExpiredLoginAddressAttempts :exec
DELETE FROM login_address_attempts
WHERE address IN (SELECT expired.address FROM login_address_attempts AS expired WHERE expired.expires_at <= now() LIMIT 100 FOR UPDATE SKIP LOCKED);
