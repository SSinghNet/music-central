-- name: InsertPendingItem :exec
INSERT INTO pending_items (id, kind, status, topic, message_key, payload, release_id, retry_count, next_retry_at)
VALUES (@id, @kind, @status, @topic, @message_key, @payload, sqlc.narg(release_id), @retry_count, sqlc.narg(next_retry_at));

-- name: InsertPendingAttempt :exec
INSERT INTO pending_attempts (pending_item_id, attempted_at, error)
VALUES (@pending_item_id, @attempted_at, @error);
