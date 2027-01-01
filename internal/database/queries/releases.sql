-- name: AnyReleaseExists :one
SELECT EXISTS (SELECT 1 FROM releases);

-- name: ReleaseExists :one
SELECT EXISTS (SELECT 1 FROM releases WHERE id = @id);

-- name: ListReleaseIDs :many
WITH matching AS NOT MATERIALIZED (
    SELECT releases.id, releases.title_search, releases.release_date, releases.created_at
    FROM releases
    WHERE (sqlc.narg(artist_id)::uuid IS NULL
           OR releases.id = ANY(ARRAY(SELECT release_artists.release_id FROM release_artists WHERE release_artists.artist_id = sqlc.narg(artist_id))))
      AND (sqlc.narg(tag_id)::uuid IS NULL
           OR releases.id = ANY(ARRAY(SELECT release_tags.release_id FROM release_tags WHERE release_tags.tag_id = sqlc.narg(tag_id))))
      AND (sqlc.narg(record_label_id)::uuid IS NULL
           OR releases.id = ANY(ARRAY(SELECT release_record_labels.release_id FROM release_record_labels WHERE release_record_labels.record_label_id = sqlc.narg(record_label_id))))
      AND (sqlc.narg(musicbrainz_id)::uuid IS NULL
           OR sqlc.narg(musicbrainz_id) IN (releases.release_group_id, releases.edition_id, releases.recording_id))
      AND (cardinality(@types::text[]) = 0 OR releases.type = ANY(@types::text[]))
      AND (sqlc.narg(released_from)::text IS NULL
           OR releases.release_date::text COLLATE "C" >= left(sqlc.narg(released_from)::text, length(releases.release_date::text)))
      AND (sqlc.narg(released_to)::text IS NULL
           OR left(releases.release_date::text, length(sqlc.narg(released_to)::text)) COLLATE "C" <= sqlc.narg(released_to)::text)
)
SELECT matching.id, (SELECT count(*) FROM matching AS counted)::integer AS total
FROM matching
LEFT JOIN (SELECT reviews.release_id, avg(reviews.score) AS average FROM reviews GROUP BY reviews.release_id) AS scores ON scores.release_id = matching.id
ORDER BY
    CASE WHEN @sort::text = 'newest' THEN matching.release_date::text END COLLATE "C" DESC NULLS LAST,
    CASE WHEN @sort::text = 'oldest' THEN matching.release_date::text END COLLATE "C" ASC NULLS LAST,
    CASE WHEN @sort::text = 'title' THEN matching.title_search END ASC,
    CASE WHEN @sort::text = 'highest_score' THEN scores.average END DESC NULLS LAST,
    CASE WHEN @sort::text = 'recently_added' THEN matching.created_at END DESC,
    matching.id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ReleaseSummaries :many
SELECT releases.id, releases.title, releases.type, coalesce(releases.release_date::text, '')::text AS release_date, releases.disambiguation, releases.edition_note,
       (SELECT count(*) FROM reviews WHERE reviews.release_id = releases.id)::integer AS review_count,
       coalesce((SELECT avg(reviews.score) FROM reviews WHERE reviews.release_id = releases.id), 0)::double precision AS average_score,
       coalesce(covers.object_key, '')::text AS cover_key, coalesce(covers.small_key, covers.object_key, '')::text AS small_cover_key
FROM releases
LEFT JOIN covers ON covers.release_id = releases.id AND covers.shown
WHERE releases.id = ANY(@ids::uuid[]);

-- name: GetRelease :one
SELECT releases.release_group_id, releases.edition_id, releases.recording_id, releases.title, releases.type, releases.secondary_types,
       coalesce(releases.release_date::text, '')::text AS release_date, coalesce(releases.first_release_date::text, '')::text AS first_release_date,
       releases.disambiguation, releases.edition_note, releases.duration_ms, releases.description_text, releases.description_source_url, releases.description_license,
       releases.listen_count, releases.listener_count, releases.musicbrainz_rating, releases.musicbrainz_votes,
       (SELECT count(*) FROM reviews WHERE reviews.release_id = releases.id)::integer AS review_count,
       coalesce((SELECT avg(reviews.score) FROM reviews WHERE reviews.release_id = releases.id), 0)::double precision AS average_score,
       coalesce(covers.object_key, '')::text AS cover_key, coalesce(covers.small_key, covers.object_key, '')::text AS small_cover_key
FROM releases
LEFT JOIN covers ON covers.release_id = releases.id AND covers.shown
WHERE releases.id = @id;

-- name: OtherEditionIDs :many
SELECT id
FROM releases
WHERE release_group_id = @release_group_id AND recording_id IS NULL AND id <> @id
ORDER BY release_date NULLS LAST, id;

-- name: ReleaseCredits :many
SELECT release_id, artist_id, name, join_phrase
FROM release_artists
WHERE release_id = ANY(@release_ids::uuid[])
ORDER BY release_id, position;

-- name: ReleaseLinks :many
SELECT type, url FROM release_links WHERE release_id = @release_id ORDER BY position;

-- name: ReleaseMedia :many
SELECT position, format, title FROM media WHERE release_id = @release_id ORDER BY position;

-- name: ReleaseTracks :many
SELECT medium_position, position, number, title, duration_ms, recording_id
FROM tracks
WHERE release_id = @release_id
ORDER BY medium_position, position;

-- name: ReleaseTrackCredits :many
SELECT medium_position, track_position, artist_id, name, join_phrase
FROM track_artists
WHERE release_id = @release_id
ORDER BY medium_position, track_position, position;

-- name: InsertAlbum :execrows
INSERT INTO releases (id, release_group_id, edition_id, title, type, secondary_types, release_date, first_release_date,
                      disambiguation, edition_note, description_text, description_source_url, description_license,
                      listen_count, listener_count, musicbrainz_rating, musicbrainz_votes, cover_art_url, missing_fields, details_due_at)
VALUES (@id, @release_group_id, sqlc.narg(edition_id), @title, @type, @secondary_types::text[],
        sqlc.narg(release_date)::text, sqlc.narg(first_release_date)::text,
        @disambiguation, @edition_note, @description_text, @description_source_url, @description_license,
        @listen_count, @listener_count, sqlc.narg(musicbrainz_rating), @musicbrainz_votes, @cover_art_url,
        @missing_fields::text[], CASE WHEN cardinality(@missing_fields::text[]) > 0 THEN now() + interval '1 hour' END)
ON CONFLICT DO NOTHING;

-- name: AlbumID :one
SELECT id
FROM releases
WHERE recording_id IS NULL AND release_group_id = @release_group_id AND edition_id IS NOT DISTINCT FROM sqlc.narg(edition_id)::uuid;

-- name: InsertTrackRelease :execrows
INSERT INTO releases (id, release_group_id, recording_id, title, type, release_date, first_release_date, disambiguation, duration_ms)
VALUES (@id, @release_group_id, @recording_id, @title, 'track',
        sqlc.narg(release_date)::text, sqlc.narg(release_date)::text, @disambiguation, sqlc.narg(duration_ms))
ON CONFLICT DO NOTHING;

-- name: TrackReleaseID :one
SELECT id FROM releases WHERE recording_id = @recording_id;

-- name: InsertReleaseCredit :exec
WITH credited AS (
    UPDATE artists SET credited = true WHERE artists.id = @artist_id AND NOT artists.credited
)
INSERT INTO release_artists (release_id, position, artist_id, name, join_phrase)
VALUES (@release_id, @position, @artist_id, @name, @join_phrase);

-- name: InsertReleaseLink :exec
INSERT INTO release_links (release_id, position, type, url)
VALUES (@release_id, @position, @type, @url);

-- name: InsertMedium :exec
INSERT INTO media (release_id, position, format, title)
VALUES (@release_id, @position, @format, @title);

-- name: InsertTrack :exec
INSERT INTO tracks (release_id, medium_position, position, number, title, duration_ms, recording_id)
VALUES (@release_id, @medium_position, @position, @number, @title, sqlc.narg(duration_ms), sqlc.narg(recording_id));

-- name: InsertTrackCredit :exec
INSERT INTO track_artists (release_id, medium_position, track_position, position, artist_id, name, join_phrase)
VALUES (@release_id, @medium_position, @track_position, @position, @artist_id, @name, @join_phrase);
