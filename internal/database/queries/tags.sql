-- name: UpsertTag :one
INSERT INTO tags (id, name)
VALUES (@id, @name)
ON CONFLICT (lower(name)) DO UPDATE SET name = tags.name
RETURNING id;

-- name: KeepOldTagNames :exec
LOCK TABLE old_tag_names IN ROW SHARE MODE;

-- name: LockOldTagNames :exec
LOCK TABLE old_tag_names IN EXCLUSIVE MODE;

-- name: TagOfOldName :one
SELECT tag_id FROM old_tag_names WHERE name = lower(@name);

-- name: NamesAfterTagChanges :many
SELECT coalesce(tags.name, wanted.name)::text AS name
FROM unnest(@names::text[]) AS wanted (name)
LEFT JOIN old_tag_names ON old_tag_names.name = lower(wanted.name)
LEFT JOIN tags ON tags.id = old_tag_names.tag_id
WHERE old_tag_names.name IS NULL OR old_tag_names.tag_id IS NOT NULL;

-- name: PutOldTagName :exec
INSERT INTO old_tag_names (name, tag_id)
SELECT lower(tags.name), sqlc.narg(leads_to)::uuid FROM tags WHERE tags.id = @id
ON CONFLICT (name) DO UPDATE SET tag_id = excluded.tag_id;

-- name: MoveOldTagNames :exec
UPDATE old_tag_names SET tag_id = @to_tag_id::uuid WHERE tag_id = @from_tag_id::uuid;

-- name: DeleteOldTagName :exec
DELETE FROM old_tag_names WHERE name = lower(@name);

-- name: LockReleaseForTag :one
SELECT id FROM releases WHERE id = @id FOR NO KEY UPDATE;

-- name: InsertReleaseTag :exec
INSERT INTO release_tags (release_id, tag_id, source)
VALUES (@release_id, @tag_id, @source)
ON CONFLICT DO NOTHING;

-- name: TagExists :one
SELECT EXISTS (SELECT 1 FROM tags WHERE id = @id);

-- name: ListTagIDs :many
SELECT tags.id, (count(*) OVER ())::integer AS total
FROM tags
ORDER BY
    CASE WHEN @most_releases::boolean THEN (SELECT count(*) FROM release_tags WHERE release_tags.tag_id = tags.id) END DESC,
    lower(tags.name)
LIMIT @row_limit OFFSET @row_offset;

-- name: TagsByID :many
SELECT tags.id, tags.name, (SELECT count(*) FROM release_tags WHERE release_tags.tag_id = tags.id)::integer AS release_count
FROM tags
WHERE tags.id = ANY(@ids::uuid[]);

-- name: ReleaseTags :many
SELECT release_tags.release_id, tags.id, tags.name, release_tags.source
FROM release_tags
JOIN tags ON tags.id = release_tags.tag_id
WHERE release_tags.release_id = ANY(@release_ids::uuid[])
ORDER BY release_tags.release_id, lower(tags.name);

-- name: OneReleaseTags :many
SELECT tags.id, tags.name, release_tags.source
FROM release_tags
JOIN tags ON tags.id = release_tags.tag_id
WHERE release_tags.release_id = @release_id
ORDER BY lower(tags.name);
