-- name: PutQueueFailure :exec
INSERT INTO queue_failures (queue, release_id, artist_id, record_label_id, cover_id, error)
VALUES (@queue, sqlc.narg(release_id), sqlc.narg(artist_id), sqlc.narg(record_label_id), sqlc.narg(cover_id), @error)
ON CONFLICT (queue, item_id) DO UPDATE SET error = excluded.error, failed_at = excluded.failed_at;

-- name: ClearQueueFailure :exec
DELETE FROM queue_failures WHERE queue = @queue AND item_id = @item_id::uuid;

-- name: ClearQueueFailures :execrows
DELETE FROM queue_failures WHERE queue = @queue AND item_id = ANY(@item_ids::uuid[]);

-- name: QueueFailureIDs :many
SELECT item_id::uuid AS item_id FROM open_queue_failures WHERE queue = @queue AND (@everything::boolean OR item_id = ANY(@ids::uuid[]));

-- name: CountQueueFailures :many
SELECT queue, count(*)::integer AS failed FROM open_queue_failures GROUP BY queue
UNION ALL
SELECT 'covers'::text AS queue, count(*)::integer AS failed FROM pending_items WHERE kind = 'missing_cover' AND status = 'escalated';

-- name: ListQueueFailures :many
SELECT failures.item_id::uuid AS item_id, coalesce(releases.title, artists.name, record_labels.name, '')::text AS name,
       releases.id AS release_id, failures.artist_id, failures.record_label_id,
       failures.error, failures.failed_at, (count(*) OVER ())::integer AS total
FROM open_queue_failures AS failures
LEFT JOIN covers ON covers.id = failures.cover_id
LEFT JOIN releases ON releases.id = coalesce(failures.release_id, covers.release_id)
LEFT JOIN artists ON artists.id = failures.artist_id
LEFT JOIN record_labels ON record_labels.id = failures.record_label_id
WHERE failures.queue = @queue
ORDER BY failures.failed_at DESC, failures.item_id
LIMIT @row_limit OFFSET @row_offset;

-- name: ListMissingCovers :many
SELECT pending_items.id, pending_items.release_id, coalesce(releases.title, '')::text AS name,
       coalesce((SELECT latest.error FROM pending_attempts AS latest WHERE latest.pending_item_id = pending_items.id ORDER BY latest.attempted_at DESC LIMIT 1), '')::text AS error,
       coalesce((SELECT max(attempts.attempted_at) FROM pending_attempts AS attempts WHERE attempts.pending_item_id = pending_items.id), pending_items.created_at)::timestamptz AS failed_at,
       (count(*) OVER ())::integer AS total
FROM pending_items
LEFT JOIN releases ON releases.id = pending_items.release_id
WHERE pending_items.kind = 'missing_cover' AND pending_items.status = 'escalated'
ORDER BY failed_at DESC, pending_items.id
LIMIT @row_limit OFFSET @row_offset;

-- name: RetryMissingCovers :execrows
UPDATE pending_items
SET status = 'retrying', retry_count = 0, next_retry_at = now()
WHERE kind = 'missing_cover' AND status = 'escalated' AND ((@everything::boolean AND retry_count > 0) OR id = ANY(@ids::uuid[]));

-- name: RequeueArtistDetails :exec
UPDATE artists SET details_due_at = now() WHERE id = ANY(@ids::uuid[]);

-- name: RequeueArtistPhotos :exec
UPDATE artists SET image_due_at = now(), image_address_stale = true WHERE id = ANY(@ids::uuid[]) AND image_source_url <> '' AND image_key = '';

-- name: RequeueReleaseLabels :exec
UPDATE releases SET record_labels_due_at = now() WHERE id = ANY(@ids::uuid[]) AND NOT record_labels_edited;

-- name: RequeueLabelDetails :exec
UPDATE record_labels SET details_due_at = now() WHERE id = ANY(@ids::uuid[]) AND musicbrainz_id IS NOT NULL AND merged_into IS NULL;

-- name: RequeueSmallCovers :exec
UPDATE covers SET small_due_at = now() WHERE id = ANY(@ids::uuid[]) AND small_key IS NULL;

-- name: RequeueReleaseDetails :exec
UPDATE releases SET details_due_at = now(), details_tries = 0 WHERE id = ANY(@ids::uuid[]) AND cardinality(missing_fields) > 0;

-- name: GiveUpArtistDetails :execrows
UPDATE artists SET details_due_at = NULL WHERE id = @id AND details_due_at = @claimed_until;

-- name: GiveUpArtistPhoto :execrows
UPDATE artists SET image_due_at = NULL WHERE id = @id AND image_due_at = @claimed_until AND image_source_url = @image_source_url;

-- name: GiveUpReleaseLabels :execrows
UPDATE releases SET record_labels_due_at = NULL WHERE id = @id AND record_labels_due_at = @claimed_until;

-- name: GiveUpLabelDetails :execrows
UPDATE record_labels SET details_due_at = NULL WHERE id = @id AND details_due_at = @claimed_until AND musicbrainz_id = @musicbrainz_id AND merged_into IS NULL;

-- name: GiveUpSmallCover :execrows
UPDATE covers SET small_due_at = NULL WHERE id = @id AND small_due_at = @claimed_until;

-- name: GiveUpReleaseDetails :execrows
UPDATE releases SET details_due_at = NULL WHERE id = @id AND details_due_at = @claimed_until;

-- name: ClaimIncompleteRelease :one
UPDATE releases
SET details_tries = details_tries + 1,
    details_due_at = now() + make_interval(secs => CASE WHEN details_tries + 1 < @frequent_tries::integer THEN @retry_seconds::float8 ELSE @late_retry_seconds::float8 END)
WHERE id = (
    SELECT due.id
    FROM releases AS due
    WHERE due.details_due_at <= now()
    ORDER BY due.details_due_at, due.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id, title, release_group_id, edition_id, details_due_at;

-- name: LockMissingFields :one
SELECT missing_fields FROM releases WHERE id = @id FOR UPDATE;

-- name: FieldsNoLongerMissing :one
UPDATE releases
SET missing_fields = ARRAY(SELECT field FROM unnest(missing_fields) AS field WHERE field <> ALL(@fields::text[])),
    details_due_at = CASE WHEN missing_fields <@ @fields::text[] THEN NULL ELSE details_due_at END
WHERE id = @id
RETURNING cardinality(missing_fields)::integer AS still_missing;
