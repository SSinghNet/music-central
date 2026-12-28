-- name: AdminListPendingItems :many
SELECT sqlc.embed(pending_items), (count(*) OVER ())::integer AS total
FROM pending_items
WHERE (cardinality(@kinds::text[]) = 0 OR kind = ANY(@kinds::text[]))
  AND (cardinality(@statuses::text[]) = 0 OR status = ANY(@statuses::text[]))
  AND (cardinality(@sources::text[]) = 0 OR (topic = 'releases' AND payload ->> 'source' = ANY(@sources::text[])))
  AND (cardinality(@patterns::text[]) = 0
       OR search_text(concat_ws(' ', payload ->> 'name',
              (SELECT string_agg(artist.name, ' ')
               FROM jsonb_array_elements_text(CASE WHEN jsonb_typeof(payload -> 'artists') = 'array' THEN payload -> 'artists' ELSE '[]' END) AS artist (name)),
              (SELECT releases.title FROM releases WHERE releases.id = pending_items.release_id),
              (SELECT string_agg(release_artists.name, ' ') FROM release_artists WHERE release_artists.release_id = pending_items.release_id)))
          LIKE ALL(@patterns::text[]))
  AND (sqlc.narg(created_from)::text IS NULL
       OR to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD') COLLATE "C" >= sqlc.narg(created_from)::text)
  AND (sqlc.narg(created_to)::text IS NULL
       OR left(to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD'), length(sqlc.narg(created_to)::text)) COLLATE "C" <= sqlc.narg(created_to)::text)
ORDER BY created_at DESC, id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: AdminPendingSources :many
SELECT DISTINCT (payload ->> 'source')::text AS source
FROM pending_items
WHERE topic = 'releases' AND jsonb_typeof(payload -> 'source') = 'string' AND payload ->> 'source' <> ''
ORDER BY source;

-- name: AdminGetPendingItem :one
SELECT id, kind, status, topic, message_key, payload, malformed, release_id, retry_count, next_retry_at, created_at
FROM pending_items
WHERE id = @id;

-- name: AdminLockPendingItem :one
SELECT id, kind, status, topic, message_key, payload, malformed, release_id, retry_count, next_retry_at, created_at
FROM pending_items
WHERE id = @id
FOR UPDATE;

-- name: AdminPendingAttempts :many
SELECT attempted_at, error FROM pending_attempts WHERE pending_item_id = @pending_item_id ORDER BY attempted_at DESC;

-- name: AdminResolvePendingItem :exec
UPDATE pending_items SET status = 'resolved', next_retry_at = NULL, release_id = @release_id WHERE id = @id;

-- name: AdminRetryPendingItem :exec
UPDATE pending_items SET status = 'retrying', retry_count = 0, next_retry_at = now() WHERE id = @id;

-- name: AdminRetryPendingItems :execrows
UPDATE pending_items
SET status = 'retrying', retry_count = 0, next_retry_at = now()
WHERE status = 'escalated' AND kind = 'unmatched_release' AND NOT malformed
  AND (cardinality(@sources::text[]) = 0 OR (topic = 'releases' AND payload ->> 'source' = ANY(@sources::text[])));

-- name: AdminDismissPendingItem :exec
UPDATE pending_items SET status = 'dismissed', next_retry_at = NULL WHERE id = @id;

-- name: AdminDismissPendingItems :execrows
UPDATE pending_items SET status = 'dismissed', next_retry_at = NULL WHERE id = ANY(@ids::uuid[]) AND status IN ('retrying', 'escalated');

-- name: AdminRestorePendingItem :exec
UPDATE pending_items SET status = 'escalated' WHERE id = @id;

-- name: AdminPendingCounts :one
SELECT (count(*) FILTER (WHERE status = 'retrying'))::integer AS retrying,
       (count(*) FILTER (WHERE status = 'escalated'))::integer AS escalated
FROM pending_items;

-- name: MovePendingItems :exec
UPDATE pending_items SET release_id = @to_release_id WHERE release_id = @from_release_id AND kind <> 'missing_cover';
