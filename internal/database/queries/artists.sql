-- name: UpsertArtist :one
INSERT INTO artists (id, musicbrainz_id, name)
VALUES (@id, @musicbrainz_id, @name)
ON CONFLICT (musicbrainz_id) DO UPDATE SET musicbrainz_id = artists.musicbrainz_id
RETURNING id;

-- name: ArtistExists :one
SELECT EXISTS (SELECT 1 FROM artists WHERE id = @id);

-- name: GetArtist :one
SELECT musicbrainz_id, name, sort_name, disambiguation, country, coalesce(begin_date::text, '')::text AS begin_date, coalesce(end_date::text, '')::text AS end_date,
       ended, bio_text, bio_source_url, bio_license
FROM artists
WHERE id = @id;

-- name: ArtistLinks :many
SELECT type, url FROM artist_links WHERE artist_id = @artist_id ORDER BY position;

-- name: ArtistsByID :many
SELECT id, name, disambiguation FROM artists WHERE id = ANY(@ids::uuid[]);
