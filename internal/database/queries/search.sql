-- name: SearchWords :many
SELECT search_text(word)::text FROM unnest(@words::text[]) AS word;

-- name: SearchReleaseIDs :many
SELECT releases.id, (count(*) OVER ())::integer AS total
FROM releases
WHERE search_text(releases.title || ' ' || coalesce((SELECT string_agg(release_artists.name, ' ') FROM release_artists WHERE release_artists.release_id = releases.id), ''))
      LIKE ALL(@patterns::text[])
ORDER BY search_text(releases.title) = search_text(@query::text) DESC, search_text(releases.title), releases.id
LIMIT @row_limit OFFSET @row_offset;

-- name: SearchArtistIDs :many
SELECT id, (count(*) OVER ())::integer AS total
FROM artists
WHERE search_text(name) LIKE ALL(@patterns::text[])
ORDER BY search_text(name) = search_text(@query::text) DESC, search_text(name), id
LIMIT @row_limit OFFSET @row_offset;

-- name: SearchTagIDs :many
SELECT id, (count(*) OVER ())::integer AS total
FROM tags
WHERE search_text(name) LIKE ALL(@patterns::text[])
ORDER BY search_text(name) = search_text(@query::text) DESC, search_text(name), id
LIMIT @row_limit OFFSET @row_offset;

-- name: SearchListIDs :many
SELECT id, (count(*) OVER ())::integer AS total
FROM lists
WHERE search_text(name) LIKE ALL(@patterns::text[])
ORDER BY search_text(name) = search_text(@query::text) DESC, search_text(name), id
LIMIT @row_limit OFFSET @row_offset;
