-- name: InsertNewMusic :exec
INSERT INTO new_music (id, event_id, release_id, source, link, publish_date, special_label)
VALUES (@id, @event_id, @release_id, @source, @link, @publish_date, @special_label)
ON CONFLICT (event_id) DO NOTHING;

-- name: ListNewMusic :many
WITH matching AS NOT MATERIALIZED (
    SELECT new_music.id, new_music.release_id, new_music.source, new_music.link, new_music.publish_date, new_music.special_label
    FROM new_music
    WHERE (cardinality(@sources::text[]) = 0 OR new_music.source = ANY(@sources::text[]))
      AND (cardinality(@special_labels::text[]) = 0 OR new_music.special_label = ANY(@special_labels::text[]))
      AND (cardinality(@types::text[]) = 0
           OR EXISTS (SELECT 1 FROM releases WHERE releases.id = new_music.release_id AND releases.type = ANY(@types::text[])))
      AND (sqlc.narg(published_from)::text IS NULL
           OR to_char(new_music.publish_date AT TIME ZONE 'UTC', 'YYYY-MM-DD') COLLATE "C" >= sqlc.narg(published_from)::text)
      AND (sqlc.narg(published_to)::text IS NULL
           OR left(to_char(new_music.publish_date AT TIME ZONE 'UTC', 'YYYY-MM-DD'), length(sqlc.narg(published_to)::text)) COLLATE "C" <= sqlc.narg(published_to)::text)
)
SELECT matching.id, matching.release_id, matching.source, matching.link, matching.publish_date, matching.special_label,
       (SELECT count(*) FROM matching AS counted)::integer AS total
FROM matching
ORDER BY matching.publish_date DESC, matching.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ReleaseNewMusic :many
SELECT id, source, link, publish_date, special_label
FROM new_music
WHERE release_id = @release_id
ORDER BY publish_date DESC, id DESC;

-- name: NewMusicSources :many
SELECT DISTINCT source FROM new_music WHERE source <> '' ORDER BY source;

-- name: NewMusicSpecialLabels :many
SELECT DISTINCT special_label FROM new_music WHERE special_label <> '' ORDER BY special_label;
