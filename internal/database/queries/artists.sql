-- name: UpsertArtist :one
INSERT INTO artists (id, musicbrainz_id, name)
VALUES (@id, @musicbrainz_id, @name)
ON CONFLICT (musicbrainz_id) DO UPDATE SET musicbrainz_id = artists.musicbrainz_id
RETURNING id;

-- name: ArtistExists :one
SELECT EXISTS (SELECT 1 FROM artists WHERE id = @id);

-- name: GetArtist :one
SELECT musicbrainz_id, name, sort_name, type, disambiguation, country, coalesce(begin_date::text, '')::text AS begin_date, coalesce(end_date::text, '')::text AS end_date,
       ended, bio_text, bio_source_url, bio_license,
       image_key, image_author, image_license, image_license_url, image_page_url
FROM artists
WHERE id = @id;

-- name: ArtistLinks :many
SELECT type, url FROM artist_links WHERE artist_id = @artist_id ORDER BY position;

-- name: ArtistsByID :many
SELECT id, name, disambiguation, image_key, image_author, image_license, image_license_url, image_page_url
FROM artists
WHERE id = ANY(@ids::uuid[]);

-- name: ListArtistIDs :many
SELECT artists.id, (count(*) OVER ())::integer AS total
FROM artists
WHERE EXISTS (SELECT 1 FROM release_artists WHERE release_artists.artist_id = artists.id)
ORDER BY artists.sort_search, artists.id
LIMIT @row_limit OFFSET @row_offset;
