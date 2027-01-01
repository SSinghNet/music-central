-- name: NewMusicSourceCounts :many
SELECT source, count(DISTINCT release_id) AS releases FROM new_music GROUP BY source ORDER BY source;

-- name: ArtistIDsByMusicBrainzID :many
SELECT id, musicbrainz_id FROM artists WHERE musicbrainz_id = ANY(@musicbrainz_ids::uuid[]);

-- name: LockReleases :many
SELECT id, type FROM releases WHERE id = ANY(@ids::uuid[]) ORDER BY id FOR UPDATE;

-- name: UpdateReleaseFields :exec
UPDATE releases
SET title = coalesce(sqlc.narg(title), title),
    type = coalesce(sqlc.narg(type), type),
    secondary_types = coalesce(sqlc.narg(secondary_types)::text[], secondary_types),
    release_date = CASE WHEN @set_release_date::boolean THEN sqlc.narg(release_date)::text ELSE release_date END,
    first_release_date = CASE WHEN @set_first_release_date::boolean THEN sqlc.narg(first_release_date)::text ELSE first_release_date END,
    disambiguation = coalesce(sqlc.narg(disambiguation), disambiguation),
    edition_note = coalesce(sqlc.narg(edition_note), edition_note),
    duration_ms = CASE WHEN @set_duration::boolean THEN sqlc.narg(duration_ms)::bigint ELSE duration_ms END,
    description_text = coalesce(sqlc.narg(description_text), description_text),
    description_source_url = coalesce(sqlc.narg(description_source_url), description_source_url),
    description_license = coalesce(sqlc.narg(description_license), description_license),
    listen_count = coalesce(sqlc.narg(listen_count), listen_count),
    listener_count = coalesce(sqlc.narg(listener_count), listener_count),
    musicbrainz_rating = CASE WHEN @set_musicbrainz_rating::boolean THEN sqlc.narg(musicbrainz_rating)::double precision ELSE musicbrainz_rating END,
    musicbrainz_votes = coalesce(sqlc.narg(musicbrainz_votes), musicbrainz_votes)
WHERE id = @id;

-- name: DeleteReleaseCredits :exec
DELETE FROM release_artists WHERE release_id = @release_id;

-- name: DeleteReleaseLinks :exec
DELETE FROM release_links WHERE release_id = @release_id;

-- name: DeleteReleaseMedia :exec
DELETE FROM media WHERE release_id = @release_id;

-- name: DeleteMusicBrainzReleaseTags :exec
DELETE FROM release_tags WHERE release_id = @release_id AND source = 'musicbrainz';

-- name: PutManualReleaseTag :exec
INSERT INTO release_tags (release_id, tag_id, source)
VALUES (@release_id, @tag_id, 'manual')
ON CONFLICT (release_id, tag_id) DO UPDATE SET source = 'manual';

-- name: DeleteReleaseTag :execrows
DELETE FROM release_tags WHERE release_id = @release_id AND tag_id = @tag_id;

-- name: RenameTag :execrows
UPDATE tags SET name = @name WHERE id = @id;

-- name: DeleteTag :execrows
DELETE FROM tags WHERE id = @id;

-- name: LockTags :many
SELECT id FROM tags WHERE id = ANY(@ids::uuid[]) ORDER BY id FOR UPDATE;

-- name: CopyTagReleases :exec
INSERT INTO release_tags (release_id, tag_id, source)
SELECT release_tags.release_id, @to_tag_id, release_tags.source
FROM release_tags
WHERE release_tags.tag_id = @from_tag_id
ON CONFLICT (release_id, tag_id) DO UPDATE SET source = 'manual' WHERE excluded.source = 'manual';

-- name: LockListsWithRelease :exec
SELECT id
FROM lists
WHERE EXISTS (SELECT 1 FROM list_items WHERE list_items.list_id = lists.id AND list_items.release_id = @release_id)
ORDER BY id
FOR UPDATE;

-- name: RematchConflicts :one
SELECT (SELECT count(*)
        FROM reviews AS moving
        JOIN reviews AS present ON present.user_id = moving.user_id AND present.release_id = @to_release_id
        WHERE moving.release_id = @from_release_id)::integer AS reviewers,
       (SELECT count(*)
        FROM list_items AS moving
        JOIN list_items AS present ON present.list_id = moving.list_id AND present.release_id = @to_release_id
        WHERE moving.release_id = @from_release_id)::integer AS lists;

-- name: MoveNewMusic :exec
UPDATE new_music SET release_id = @to_release_id WHERE release_id = @from_release_id;

-- name: MoveReviews :exec
UPDATE reviews SET release_id = @to_release_id WHERE release_id = @from_release_id;

-- name: MoveListItems :exec
UPDATE list_items SET release_id = @to_release_id WHERE release_id = @from_release_id;

-- name: MoveLegacyAlbums :exec
UPDATE legacy_albums SET release_id = @to_release_id WHERE release_id = @from_release_id;

-- name: CopyManualReleaseTags :exec
INSERT INTO release_tags (release_id, tag_id, source)
SELECT @to_release_id, release_tags.tag_id, release_tags.source
FROM release_tags
WHERE release_tags.release_id = @from_release_id AND release_tags.source = 'manual'
ON CONFLICT (release_id, tag_id) DO UPDATE SET source = 'manual';

-- name: DeleteManualReleaseTags :exec
DELETE FROM release_tags WHERE release_id = @release_id AND source = 'manual';

-- name: DeleteReleaseWithoutAdminCovers :exec
DELETE FROM releases
WHERE releases.id = @id
  AND NOT EXISTS (SELECT 1 FROM covers WHERE covers.release_id = releases.id AND covers.source = 'admin');

-- name: ReleaseUses :one
SELECT (SELECT count(*) FROM reviews WHERE reviews.release_id = @release_id::uuid)::integer AS reviews,
       (SELECT count(*) FROM listened WHERE listened.release_id = @release_id::uuid)::integer AS listened,
       (SELECT count(*) FROM list_items WHERE list_items.release_id = @release_id::uuid)::integer AS list_items,
       (SELECT count(*) FROM to_listen WHERE to_listen.release_id = @release_id::uuid)::integer AS to_listen,
       (SELECT count(*)
        FROM pending_items
        WHERE pending_items.release_id = @release_id::uuid AND pending_items.kind <> 'missing_cover'
          AND pending_items.status IN ('retrying', 'escalated'))::integer AS pending_items;

-- name: KeepItemsAsDismissed :exec
UPDATE pending_items
SET kind = 'unmatched_release', status = 'dismissed', release_id = NULL
WHERE release_id = @release_id
  AND ((topic = 'releases' AND kind = 'unmatched_release') OR (topic = 'legacy-albums' AND status = 'dismissed'));

-- name: DismissMentions :exec
INSERT INTO pending_items (id, kind, status, topic, message_key, payload)
SELECT uuidv7(), 'unmatched_release', 'dismissed', 'releases', new_music.event_id,
       jsonb_build_object(
           'id', new_music.event_id, 'name', releases.title,
           'artists', to_jsonb(ARRAY(SELECT release_artists.name FROM release_artists WHERE release_artists.release_id = releases.id ORDER BY release_artists.position)),
           'publish_date', new_music.publish_date, 'link', new_music.link, 'source', new_music.source,
           'release_type', CASE WHEN releases.type = 'track' THEN 'track' ELSE 'album' END, 'special', new_music.special_label)
FROM new_music
JOIN releases ON releases.id = new_music.release_id
WHERE new_music.release_id = @release_id
ON CONFLICT (topic, message_key) WHERE topic <> '' AND NOT malformed DO NOTHING;

-- name: DeleteRelease :exec
DELETE FROM releases WHERE id = @id;

-- name: DeleteMediumTracks :exec
DELETE FROM tracks WHERE release_id = @release_id AND medium_position = @medium_position;

-- name: UpdateArtist :execrows
UPDATE artists
SET name = coalesce(sqlc.narg(name), name),
    sort_name = coalesce(sqlc.narg(sort_name), sort_name),
    bio_text = coalesce(sqlc.narg(bio_text), bio_text),
    bio_source_url = coalesce(sqlc.narg(bio_source_url), bio_source_url),
    bio_license = coalesce(sqlc.narg(bio_license), bio_license),
    edited_fields = ARRAY(SELECT DISTINCT field FROM unnest(edited_fields || @edited_fields::text[]) AS field ORDER BY field)
WHERE id = @id;

-- name: ListArtistEdits :one
SELECT edited_fields FROM artists WHERE id = @id;

-- name: ResetArtistFields :exec
UPDATE artists
SET edited_fields = ARRAY(SELECT field FROM unnest(edited_fields) AS field WHERE field <> ALL(@fields::text[]) ORDER BY field),
    details_due_at = now()
WHERE id = @id;

-- name: ClearArtistImage :exec
UPDATE artists
SET image_key = '', image_source_url = '', image_due_at = NULL, image_author = '', image_license = '', image_license_url = '', image_page_url = ''
WHERE id = @id;
