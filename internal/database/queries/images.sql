-- name: PutUnusedImage :exec
INSERT INTO unused_images (object_key, delete_after)
VALUES (@object_key, now() + make_interval(secs => @delay_seconds))
ON CONFLICT (object_key) DO UPDATE SET delete_after = excluded.delete_after;

-- name: UseImage :execrows
DELETE FROM unused_images WHERE object_key = @object_key;

-- name: LockDueUnusedImage :one
SELECT object_key
FROM unused_images
WHERE delete_after <= now()
ORDER BY delete_after
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: DelayUnusedImage :exec
UPDATE unused_images SET delete_after = now() + make_interval(secs => @delay_seconds) WHERE object_key = @object_key;

-- name: PutReleaseCoversUnused :exec
INSERT INTO unused_images (object_key, delete_after)
SELECT stored.object_key, now()
FROM covers
CROSS JOIN LATERAL unnest(ARRAY[covers.object_key, covers.small_key]) AS stored (object_key)
WHERE covers.release_id = @release_id AND stored.object_key IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM covers AS added WHERE added.release_id = covers.release_id AND added.source = 'admin')
ON CONFLICT (object_key) DO NOTHING;

-- name: ClaimReleaseWithoutCover :one
UPDATE releases
SET cover_due_at = now() + make_interval(secs => @lease_seconds)
WHERE id = (
    SELECT due.id
    FROM releases AS due
    WHERE due.cover_due_at <= now()
      AND NOT EXISTS (SELECT 1 FROM pending_items WHERE pending_items.release_id = due.id AND pending_items.kind = 'missing_cover')
    ORDER BY due.cover_due_at, due.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id;

-- name: ClaimMissingCover :one
UPDATE pending_items
SET next_retry_at = now() + make_interval(secs => @lease_seconds)
WHERE id = (
    SELECT due.id
    FROM pending_items AS due
    WHERE due.status = 'retrying' AND due.kind = 'missing_cover' AND due.next_retry_at <= now()
    ORDER BY due.next_retry_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id, release_id, next_retry_at;

-- name: CoverSource :one
SELECT release_group_id, edition_id, cover_art_url FROM releases WHERE id = @id;

-- name: SetCoverArtURL :exec
UPDATE releases SET cover_art_url = @cover_art_url WHERE id = @id;

-- name: CoverHandled :exec
UPDATE releases SET cover_due_at = NULL WHERE id = @id;

-- name: LockRelease :one
SELECT id FROM releases WHERE id = @id FOR UPDATE;

-- name: ParkMissingCover :exec
INSERT INTO pending_items (id, kind, status, release_id, next_retry_at)
VALUES (@id, 'missing_cover', 'retrying', @release_id, now() + make_interval(secs => @delay_seconds));

-- name: ResolveMissingCover :exec
UPDATE pending_items
SET status = 'resolved', next_retry_at = NULL
WHERE release_id = @release_id AND kind = 'missing_cover' AND status IN ('retrying', 'escalated');

-- name: ReopenMissingCover :exec
UPDATE pending_items
SET status = CASE status WHEN 'resolved' THEN 'escalated' ELSE status END, retry_count = 0
WHERE release_id = @release_id AND kind = 'missing_cover' AND status IN ('resolved', 'dismissed');

-- name: AddMissingCover :exec
INSERT INTO pending_items (id, kind, status, release_id)
SELECT @id, 'missing_cover', 'escalated', releases.id
FROM releases
WHERE releases.id = @release_id AND releases.cover_due_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM pending_items WHERE pending_items.release_id = releases.id AND pending_items.kind = 'missing_cover');

-- name: HasCover :one
SELECT EXISTS (SELECT 1 FROM covers WHERE release_id = @release_id);

-- name: HasCoverFrom :one
SELECT EXISTS (SELECT 1 FROM covers WHERE release_id = @release_id AND source = @source);

-- name: HasMissingCoverItem :one
SELECT EXISTS (SELECT 1 FROM pending_items WHERE release_id = @release_id AND kind = 'missing_cover');

-- name: InsertCover :exec
INSERT INTO covers (id, release_id, source, object_key, small_key) VALUES (@id, @release_id, @source, @object_key, nullif(@small_key::text, ''));

-- name: HideCovers :exec
UPDATE covers SET shown = false WHERE release_id = @release_id AND shown;

-- name: ShowCover :execrows
UPDATE covers SET shown = true WHERE id = @id AND release_id = @release_id;

-- name: ShowNewestCoverIfNone :exec
UPDATE covers
SET shown = true
WHERE id = (SELECT newest.id FROM covers AS newest WHERE newest.release_id = @release_id ORDER BY newest.created_at DESC, newest.id DESC LIMIT 1)
  AND NOT EXISTS (SELECT 1 FROM covers AS current WHERE current.release_id = @release_id AND current.shown);

-- name: ListCovers :many
SELECT id, source, object_key, shown, created_at
FROM covers
WHERE release_id = @release_id
ORDER BY shown DESC, created_at DESC, id DESC;

-- name: GetCover :one
SELECT id, source, object_key, shown, created_at FROM covers WHERE id = @id;

-- name: DeleteCover :one
DELETE FROM covers WHERE id = @id AND release_id = @release_id RETURNING object_key, coalesce(small_key, '')::text AS small_key;

-- name: ClaimCoverWithoutSmall :one
UPDATE covers
SET small_due_at = now() + make_interval(secs => @lease_seconds)
WHERE id = (
    SELECT due.id
    FROM covers AS due
    WHERE due.small_due_at <= now()
    ORDER BY due.small_due_at, due.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id, release_id, object_key, small_due_at;

-- name: SetSmallCover :execrows
UPDATE covers SET small_key = @small_key::text, small_due_at = NULL WHERE id = @id AND small_due_at IS NOT NULL;

-- name: SmallCoverHandled :exec
UPDATE covers SET small_due_at = NULL WHERE id = @id;

-- name: LockArtistImage :one
SELECT image_key, image_source_url, ('image' = ANY(edited_fields))::boolean AS image_edited FROM artists WHERE id = @id FOR UPDATE;

-- name: ReplaceArtistImageSource :exec
UPDATE artists
SET image_key = '', image_source_url = @image_source_url, image_author = @image_author, image_license = @image_license,
    image_license_url = @image_license_url, image_page_url = @image_page_url,
    image_due_at = CASE WHEN @image_source_url::text = '' THEN NULL ELSE now() END, image_address_stale = false
WHERE id = @id;

-- name: RefreshArtistImageSource :execrows
UPDATE artists
SET image_source_url = @image_source_url, image_author = @image_author, image_license = @image_license,
    image_license_url = @image_license_url, image_page_url = @image_page_url,
    image_due_at = CASE WHEN @image_source_url::text = '' THEN NULL ELSE image_due_at END, image_address_stale = false
WHERE id = @id AND image_due_at = @claimed_until AND image_key = '' AND NOT ('image' = ANY(edited_fields));

-- name: ClaimArtistWithoutImage :one
UPDATE artists
SET image_due_at = now() + make_interval(secs => @lease_seconds)
WHERE id = (
    SELECT due.id
    FROM artists AS due
    WHERE due.image_due_at <= now()
    ORDER BY due.image_due_at, due.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id, musicbrainz_id, name, image_source_url, image_due_at, image_address_stale;

-- name: SetArtistImage :execrows
UPDATE artists SET image_key = @image_key, image_due_at = NULL WHERE id = @id AND image_source_url = @image_source_url AND image_key = '';

-- name: SetPicture :one
UPDATE users
SET picture_key = @picture_key
FROM (SELECT users.id, users.picture_key FROM users WHERE users.id = @id FOR UPDATE) AS previous
WHERE users.id = previous.id
RETURNING previous.picture_key;

-- name: SetArtistImageByHand :exec
UPDATE artists
SET image_key = @image_key, image_source_url = '', image_due_at = NULL,
    image_author = @image_author, image_license = @image_license, image_license_url = @image_license_url, image_page_url = @image_page_url,
    edited_fields = ARRAY(SELECT DISTINCT field FROM unnest(edited_fields || 'image'::text) AS field ORDER BY field)
WHERE id = @id;

-- name: PutEveryReleaseCoverUnused :exec
INSERT INTO unused_images (object_key, delete_after)
SELECT stored.object_key, now()
FROM covers
CROSS JOIN LATERAL unnest(ARRAY[covers.object_key, covers.small_key]) AS stored (object_key)
WHERE covers.release_id = @release_id AND stored.object_key IS NOT NULL
ON CONFLICT (object_key) DO NOTHING;
