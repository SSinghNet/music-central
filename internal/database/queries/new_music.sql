-- name: InsertNewMusic :exec
INSERT INTO new_music (id, event_id, release_id, source, link, publish_date, special_label)
VALUES (@id, @event_id, @release_id, @source, @link, @publish_date, @special_label)
ON CONFLICT (event_id) DO NOTHING;

-- name: ListNewMusic :many
SELECT new_music.id, new_music.release_id, new_music.source, new_music.link, new_music.publish_date, new_music.special_label,
       (count(*) OVER ())::integer AS total
FROM new_music
JOIN releases ON releases.id = new_music.release_id
WHERE (cardinality(@sources::text[]) = 0 OR new_music.source = ANY(@sources::text[]))
  AND (cardinality(@special_labels::text[]) = 0 OR new_music.special_label = ANY(@special_labels::text[]))
  AND (cardinality(@types::text[]) = 0 OR releases.type = ANY(@types::text[]))
  AND (sqlc.narg(published_from)::text IS NULL
       OR to_char(new_music.publish_date AT TIME ZONE 'UTC', 'YYYY-MM-DD') COLLATE "C" >= sqlc.narg(published_from)::text)
  AND (sqlc.narg(published_to)::text IS NULL
       OR left(to_char(new_music.publish_date AT TIME ZONE 'UTC', 'YYYY-MM-DD'), length(sqlc.narg(published_to)::text)) COLLATE "C" <= sqlc.narg(published_to)::text)
ORDER BY new_music.publish_date DESC, new_music.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: NewMusicSources :many
SELECT DISTINCT source FROM new_music WHERE source <> '' ORDER BY source;

-- name: NewMusicSpecialLabels :many
SELECT DISTINCT special_label FROM new_music WHERE special_label <> '' ORDER BY special_label;
