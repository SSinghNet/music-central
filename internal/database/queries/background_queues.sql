-- name: BackgroundQueues :many
WITH work AS (
    SELECT 'artist_details'::text AS queue, id AS item_id, details_due_at AS due_at
    FROM artists
    WHERE credited AND EXISTS (SELECT 1 FROM release_artists WHERE release_artists.artist_id = artists.id)
    UNION ALL
    SELECT 'release_labels'::text AS queue, id AS item_id, record_labels_due_at AS due_at FROM releases
    UNION ALL
    SELECT 'label_details'::text AS queue, id AS item_id, details_due_at AS due_at
    FROM record_labels
    WHERE musicbrainz_id IS NOT NULL AND merged_into IS NULL
      AND EXISTS (SELECT 1 FROM release_record_labels WHERE release_record_labels.record_label_id = record_labels.id)
    UNION ALL
    SELECT 'covers'::text AS queue, id AS item_id, cover_due_at AS due_at
    FROM releases
    WHERE NOT EXISTS (
        SELECT 1 FROM pending_items
        WHERE pending_items.release_id = releases.id AND pending_items.kind = 'missing_cover'
          AND (pending_items.status <> 'resolved' OR releases.cover_due_at IS NOT NULL)
    )
    UNION ALL
    SELECT 'covers'::text AS queue, id AS item_id, next_retry_at AS due_at FROM pending_items WHERE kind = 'missing_cover' AND status = 'retrying'
    UNION ALL
    SELECT 'small_covers'::text AS queue, id AS item_id, small_due_at AS due_at FROM covers
    UNION ALL
    SELECT 'artist_photos'::text AS queue, id AS item_id, image_due_at AS due_at FROM artists WHERE image_source_url <> ''
    UNION ALL
    SELECT 'release_details'::text AS queue, id AS item_id, details_due_at AS due_at FROM releases WHERE type <> 'track'
)
SELECT queue,
       (count(*) FILTER (WHERE due_at IS NULL))::integer AS done,
       (count(*) FILTER (WHERE due_at <= now()))::integer AS waiting,
       (count(*) FILTER (WHERE due_at > now()))::integer AS retrying,
       coalesce(min(due_at) FILTER (WHERE due_at > now()), now())::timestamptz AS next_retry_at
FROM work
WHERE NOT EXISTS (SELECT 1 FROM queue_failures WHERE queue_failures.queue = work.queue AND queue_failures.item_id = work.item_id)
GROUP BY queue;
