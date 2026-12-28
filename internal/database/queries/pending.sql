-- name: InsertPendingItem :exec
INSERT INTO pending_items (id, kind, status, topic, message_key, payload, release_id, retry_count, next_retry_at)
VALUES (@id, @kind, @status, @topic, @message_key, @payload, sqlc.narg(release_id), @retry_count, sqlc.narg(next_retry_at));

-- name: InsertPendingAttempt :exec
INSERT INTO pending_attempts (pending_item_id, attempted_at, error)
VALUES (@pending_item_id, @attempted_at, @error);

-- name: InsertPendingAttemptUnlessRepeated :exec
INSERT INTO pending_attempts (pending_item_id, attempted_at, error)
SELECT @pending_item_id::uuid, @attempted_at::timestamptz, @error::text
WHERE @error::text IS DISTINCT FROM (
    SELECT latest.error FROM pending_attempts AS latest WHERE latest.pending_item_id = @pending_item_id::uuid ORDER BY latest.attempted_at DESC LIMIT 1
);

-- name: DeleteOldPendingAttempts :exec
DELETE FROM pending_attempts
WHERE pending_attempts.pending_item_id = @pending_item_id
  AND pending_attempts.attempted_at IN (
      SELECT old.attempted_at FROM pending_attempts AS old WHERE old.pending_item_id = @pending_item_id ORDER BY old.attempted_at DESC OFFSET @kept::integer
  );
