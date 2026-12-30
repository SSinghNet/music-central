-- name: UpsertRecordLabel :one
INSERT INTO record_labels (id, musicbrainz_id, name, musicbrainz_name)
VALUES (@id, @musicbrainz_id, @name, @name)
ON CONFLICT (musicbrainz_id) DO UPDATE
SET musicbrainz_name = excluded.name, name = CASE WHEN record_labels.name_edited THEN record_labels.name ELSE excluded.name END
RETURNING coalesce(merged_into, id)::uuid AS id;

-- name: RecordLabelNamed :one
SELECT coalesce(merged_into, id)::uuid AS id
FROM record_labels
WHERE lower(name) = lower(@name) OR lower(musicbrainz_name) = lower(@name)
ORDER BY lower(name) = lower(@name) DESC,
         (SELECT count(*) FROM release_record_labels WHERE release_record_labels.record_label_id = record_labels.id) DESC,
         merged_into IS NULL DESC, id
LIMIT 1;

-- name: AddRecordLabel :one
INSERT INTO record_labels (id, name)
VALUES (@id, @name)
ON CONFLICT (lower(name)) WHERE musicbrainz_id IS NULL AND merged_into IS NULL DO UPDATE SET name = record_labels.name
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
RETURNING id, title, release_group_id, edition_id, record_labels_due_at;

-- name: LockReleaseForRecordLabels :one
SELECT id FROM releases WHERE id = @id AND NOT record_labels_edited FOR UPDATE;

-- name: ReleaseRecordLabels :many
SELECT record_labels.id, record_labels.name
FROM release_record_labels
JOIN record_labels ON record_labels.id = release_record_labels.record_label_id
WHERE release_record_labels.release_id = @release_id
ORDER BY release_record_labels.position;

-- name: ResolveRecordLabel :one
SELECT coalesce(merged_into, id)::uuid AS id FROM record_labels WHERE id = @id;

-- name: HoldRecordLabel :one
SELECT coalesce(merged_into, id)::uuid AS id FROM record_labels WHERE id = @id FOR SHARE;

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

-- name: RecordLabelsByMusicBrainzID :many
SELECT found.musicbrainz_id, shown.id, shown.name, (found.name_edited OR found.merged_into IS NOT NULL)::boolean AS name_kept
FROM record_labels AS found
JOIN record_labels AS shown ON shown.id = coalesce(found.merged_into, found.id)
WHERE found.musicbrainz_id = ANY(@musicbrainz_ids::uuid[]);

-- name: RenameRecordLabel :execrows
UPDATE record_labels SET name = @name, name_edited = @name <> musicbrainz_name WHERE id = @id AND merged_into IS NULL;

-- name: ResetRecordLabelName :execrows
UPDATE record_labels SET name = musicbrainz_name, name_edited = false WHERE id = @id AND merged_into IS NULL AND musicbrainz_name <> '';

-- name: LockRecordLabels :many
SELECT id, musicbrainz_id, musicbrainz_name FROM record_labels WHERE id = ANY(@ids::uuid[]) AND merged_into IS NULL ORDER BY id FOR UPDATE;

-- name: MoveRecordLabelReleases :exec
UPDATE release_record_labels
SET record_label_id = @to_id
WHERE release_record_labels.record_label_id = @from_id
  AND NOT EXISTS (SELECT 1 FROM release_record_labels AS kept WHERE kept.release_id = release_record_labels.release_id AND kept.record_label_id = @to_id);

-- name: DeleteRecordLabelReleases :exec
DELETE FROM release_record_labels WHERE record_label_id = @record_label_id;

-- name: PointRecordLabelsTo :exec
UPDATE record_labels SET merged_into = @to_id WHERE id = @from_id OR merged_into = @from_id;

-- name: ForgetRecordLabelMusicBrainzID :exec
UPDATE record_labels SET musicbrainz_id = NULL WHERE id = @id;

-- name: GiveRecordLabelMusicBrainzID :exec
UPDATE record_labels
SET musicbrainz_id = @musicbrainz_id, musicbrainz_name = @musicbrainz_name, name_edited = name <> @musicbrainz_name, details_due_at = now()
WHERE id = @id;

-- name: ClaimRecordLabelWithoutDetails :one
UPDATE record_labels
SET details_due_at = now() + make_interval(secs => @lease_seconds)
WHERE id = (
    SELECT due.id
    FROM record_labels AS due
    WHERE due.details_due_at <= now() AND due.musicbrainz_id IS NOT NULL AND due.merged_into IS NULL
      AND EXISTS (SELECT 1 FROM release_record_labels WHERE release_record_labels.record_label_id = due.id)
    ORDER BY due.details_due_at, due.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id, musicbrainz_id, name, details_due_at;

-- name: SetRecordLabelDetails :execrows
UPDATE record_labels
SET country = @country, begin_date = sqlc.narg(begin_date)::text, end_date = sqlc.narg(end_date)::text, ended = @ended,
    description_text = CASE WHEN @complete::boolean THEN @description_text::text ELSE description_text END,
    description_source_url = CASE WHEN @complete::boolean THEN @description_source_url::text ELSE description_source_url END,
    description_license = CASE WHEN @complete::boolean THEN @description_license::text ELSE description_license END,
    details_due_at = CASE WHEN @complete::boolean THEN NULL ELSE details_due_at END
WHERE id = @id AND musicbrainz_id = @musicbrainz_id;

-- name: DeleteRecordLabelLinks :exec
DELETE FROM record_label_links WHERE record_label_id = @record_label_id;

-- name: InsertRecordLabelLink :exec
INSERT INTO record_label_links (record_label_id, position, type, url) VALUES (@record_label_id, @position, @type, @url);

-- name: DeleteRecordLabelParents :exec
DELETE FROM record_label_parents WHERE record_label_id = @record_label_id;

-- name: InsertRecordLabelParent :exec
INSERT INTO record_label_parents (record_label_id, position, musicbrainz_id, name)
VALUES (@record_label_id, @position, @musicbrainz_id, @name)
ON CONFLICT (record_label_id, musicbrainz_id) DO NOTHING;

-- name: RecordLabelDetails :one
SELECT musicbrainz_id, country, coalesce(begin_date::text, '')::text AS begin_date, coalesce(end_date::text, '')::text AS end_date, ended,
       description_text, description_source_url, description_license
FROM record_labels
WHERE id = @id;

-- name: RecordLabelLinks :many
SELECT type, url FROM record_label_links WHERE record_label_id = @record_label_id ORDER BY position;

-- name: RecordLabelParents :many
SELECT shown.id AS catalog_id, coalesce(shown.name, record_label_parents.name)::text AS name
FROM record_label_parents
LEFT JOIN record_labels AS known ON known.musicbrainz_id = record_label_parents.musicbrainz_id
LEFT JOIN record_labels AS shown ON shown.id = coalesce(known.merged_into, known.id)
     AND EXISTS (SELECT 1 FROM release_record_labels WHERE release_record_labels.record_label_id = shown.id)
WHERE record_label_parents.record_label_id = @record_label_id
  AND coalesce(known.merged_into, known.id) IS DISTINCT FROM record_label_parents.record_label_id
ORDER BY record_label_parents.position;
