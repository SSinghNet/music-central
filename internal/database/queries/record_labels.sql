-- name: UpsertRecordLabel :one
INSERT INTO record_labels (id, musicbrainz_id, name)
VALUES (@id, @musicbrainz_id, @name)
ON CONFLICT (musicbrainz_id) DO UPDATE SET name = excluded.name
RETURNING id;

-- name: RecordLabelNamed :one
SELECT id
FROM record_labels
WHERE lower(name) = lower(@name)
ORDER BY (SELECT count(*) FROM release_record_labels WHERE release_record_labels.record_label_id = record_labels.id) DESC, id
LIMIT 1;

-- name: AddRecordLabel :one
INSERT INTO record_labels (id, name)
VALUES (@id, @name)
ON CONFLICT (lower(name)) WHERE musicbrainz_id IS NULL DO UPDATE SET name = record_labels.name
RETURNING id;

-- name: DeleteReleaseRecordLabels :exec
DELETE FROM release_record_labels WHERE release_id = @release_id;

-- name: InsertReleaseRecordLabel :exec
INSERT INTO release_record_labels (release_id, position, record_label_id)
VALUES (@release_id, @position, @record_label_id)
ON CONFLICT (release_id, record_label_id) DO NOTHING;

-- name: RecordLabelsHandled :exec
UPDATE releases SET record_labels_due_at = NULL, record_labels_edited = @edited WHERE id = @id;

-- name: ClaimReleaseWithoutRecordLabels :one
UPDATE releases
SET record_labels_due_at = now() + make_interval(secs => @lease_seconds)
WHERE id = (
    SELECT due.id
    FROM releases AS due
    WHERE due.record_labels_due_at <= now()
    ORDER BY due.record_labels_due_at, due.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id, title, release_group_id, edition_id;

-- name: LockReleaseForRecordLabels :one
SELECT id FROM releases WHERE id = @id AND NOT record_labels_edited FOR UPDATE;

-- name: ReleaseRecordLabels :many
SELECT record_labels.id, record_labels.name
FROM release_record_labels
JOIN record_labels ON record_labels.id = release_record_labels.record_label_id
WHERE release_record_labels.release_id = @release_id
ORDER BY release_record_labels.position;

-- name: RecordLabelExists :one
SELECT EXISTS (SELECT 1 FROM record_labels WHERE id = @id);

-- name: ListRecordLabelIDs :many
SELECT record_labels.id, (count(*) OVER ())::integer AS total
FROM record_labels
JOIN (
    SELECT release_record_labels.record_label_id, count(*) AS releases FROM release_record_labels GROUP BY release_record_labels.record_label_id
) AS used ON used.record_label_id = record_labels.id
ORDER BY CASE WHEN @most_releases::boolean THEN used.releases END DESC, record_labels.name_search, record_labels.id
LIMIT @row_limit OFFSET @row_offset;

-- name: RecordLabelsByID :many
SELECT record_labels.id, record_labels.name,
       (SELECT count(*) FROM release_record_labels WHERE release_record_labels.record_label_id = record_labels.id)::integer AS release_count
FROM record_labels
WHERE record_labels.id = ANY(@ids::uuid[]);

-- name: SearchRecordLabelIDs :many
SELECT id, (count(*) OVER ())::integer AS total
FROM record_labels
WHERE name_search LIKE (@patterns::text[])[1] AND name_search LIKE ALL(@patterns::text[])
  AND EXISTS (SELECT 1 FROM release_record_labels WHERE release_record_labels.record_label_id = record_labels.id)
ORDER BY name_search = search_text(@query::text) DESC, name_search, id
LIMIT @row_limit OFFSET @row_offset;

-- name: RecordLabelIDsByMusicBrainzID :many
SELECT id, musicbrainz_id FROM record_labels WHERE musicbrainz_id = ANY(@musicbrainz_ids::uuid[]);
