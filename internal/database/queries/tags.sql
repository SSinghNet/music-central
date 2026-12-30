-- name: UpsertTag :one
INSERT INTO tags (id, name)
VALUES (@id, @name)
ON CONFLICT (lower(name)) DO UPDATE SET name = tags.name
RETURNING id;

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
