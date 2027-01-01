-- name: SearchWords :many
SELECT search_text(word)::text FROM unnest(@words::text[]) AS word;

-- name: SearchReleaseIDs :many
SELECT releases.id, (count(*) OVER ())::integer AS total
FROM releases
WHERE releases.id = ANY(ARRAY(
          SELECT titled.id FROM releases AS titled WHERE titled.title_search LIKE (@patterns::text[])[1]
          UNION
          SELECT credited.release_id FROM release_artists AS credited WHERE credited.name_search LIKE (@patterns::text[])[1]))
  AND (releases.title_search || ' ' || coalesce((SELECT string_agg(release_artists.name_search, ' ') FROM release_artists WHERE release_artists.release_id = releases.id), ''))
      LIKE ALL(@patterns::text[])
ORDER BY releases.title_search = search_text(@query::text) DESC, releases.title_search, releases.id
LIMIT @row_limit OFFSET @row_offset;

-- name: SearchArtistIDs :many
SELECT id, (count(*) OVER ())::integer AS total
FROM artists
WHERE name_search LIKE (@patterns::text[])[1] AND name_search LIKE ALL(@patterns::text[])
  AND (EXISTS (SELECT 1 FROM release_artists WHERE release_artists.artist_id = artists.id)
       OR EXISTS (SELECT 1 FROM track_artists WHERE track_artists.artist_id = artists.id))
ORDER BY name_search = search_text(@query::text) DESC, name_search, id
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
