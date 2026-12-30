-- name: MentionSeen :one
SELECT (EXISTS (SELECT 1 FROM new_music WHERE event_id = @message_key)
     OR EXISTS (SELECT 1 FROM pending_items WHERE topic = @topic AND message_key = @message_key AND NOT malformed))::boolean AS seen;

-- name: LegacyAlbumSeen :one
SELECT (EXISTS (SELECT 1 FROM legacy_albums WHERE legacy_id = @legacy_id)
     OR EXISTS (SELECT 1 FROM pending_items WHERE topic = @topic AND message_key = @message_key AND NOT malformed))::boolean AS seen;

-- name: ParkRetrying :execrows
INSERT INTO pending_items (id, kind, status, topic, message_key, payload, next_retry_at)
VALUES (@id, 'unmatched_release', 'retrying', @topic, @message_key, @payload, now() + make_interval(secs => @delay_seconds))
ON CONFLICT (topic, message_key) WHERE topic <> '' AND NOT malformed DO NOTHING;

-- name: ParkWithoutScore :execrows
INSERT INTO pending_items (id, kind, status, topic, message_key, payload, release_id)
VALUES (@id, 'review_without_score', 'escalated', @topic, @message_key, @payload, @release_id)
ON CONFLICT (topic, message_key) WHERE topic <> '' AND NOT malformed DO NOTHING;

-- name: ParkMalformed :execrows
INSERT INTO pending_items (id, kind, status, topic, message_key, payload, malformed)
SELECT @id, 'unmatched_release', 'escalated', @topic, @message_key, @payload, true
WHERE NOT EXISTS (
    SELECT 1 FROM pending_items WHERE topic = @topic AND message_key = @message_key AND payload = @payload AND malformed
);

-- name: ClaimPendingItem :one
UPDATE pending_items
SET next_retry_at = now() + make_interval(secs => @lease_seconds)
WHERE id = (
    SELECT due.id
    FROM pending_items AS due
    WHERE due.status = 'retrying' AND due.kind <> 'missing_cover' AND due.next_retry_at <= now()
    ORDER BY due.next_retry_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id, kind, topic, message_key, payload, next_retry_at;

-- name: LockClaimedItem :one
SELECT id FROM pending_items WHERE id = @id AND status = 'retrying' AND next_retry_at = @claimed_until FOR UPDATE;

-- name: FailClaimedItem :one
UPDATE pending_items
SET retry_count = retry_count + 1,
    status = CASE WHEN @give_up::boolean OR retry_count + 1 >= @max_retries THEN 'escalated' ELSE 'retrying' END,
    next_retry_at = CASE WHEN @give_up::boolean OR retry_count + 1 >= @max_retries THEN NULL ELSE now() + make_interval(secs => @delay_seconds) END
WHERE id = @id AND status = 'retrying' AND next_retry_at = @claimed_until
RETURNING status;

-- name: PostponeClaimedItem :execrows
UPDATE pending_items
SET next_retry_at = now() + make_interval(secs => @delay_seconds)
WHERE id = @id AND status = 'retrying' AND next_retry_at = @claimed_until;

-- name: LockItemToComplete :one
SELECT kind, status, topic, message_key, payload, release_id FROM pending_items WHERE id = @id FOR UPDATE;

-- name: MarkItemCompleted :exec
UPDATE pending_items SET status = 'resolved', next_retry_at = NULL, release_id = @release_id WHERE id = @id;

-- name: AwaitScore :exec
UPDATE pending_items
SET kind = 'review_without_score', status = 'escalated', next_retry_at = NULL, release_id = @release_id
WHERE id = @id;

-- name: InsertLegacyAlbum :execrows
INSERT INTO legacy_albums (legacy_id, release_id)
VALUES (@legacy_id, @release_id)
ON CONFLICT (legacy_id) DO NOTHING;

-- name: InsertLegacyReview :execrows
WITH heard AS (
    DELETE FROM to_listen
    WHERE to_listen.user_id = @user_id AND to_listen.release_id = @release_id
      AND NOT EXISTS (SELECT 1 FROM reviews WHERE reviews.user_id = @user_id AND reviews.release_id = @release_id)
)
INSERT INTO reviews (id, user_id, release_id, score, text_markdown, created_at, updated_at)
VALUES (@id, @user_id, @release_id, @score, @text_markdown, @created_at, @updated_at)
ON CONFLICT (user_id, release_id) DO NOTHING;

-- name: SameReviewExists :one
SELECT EXISTS (
    SELECT 1 FROM reviews WHERE user_id = @user_id AND release_id = @release_id AND score = @score AND text_markdown = @text_markdown
);

-- name: ClaimArtistWithoutDetails :one
UPDATE artists
SET details_due_at = now() + make_interval(secs => @lease_seconds)
WHERE id = (
    SELECT due.id
    FROM artists AS due
    WHERE due.credited AND due.details_due_at <= now() AND EXISTS (SELECT 1 FROM release_artists WHERE release_artists.artist_id = due.id)
    ORDER BY due.details_due_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING id, musicbrainz_id, name, details_due_at;

-- name: SetArtistDetails :exec
UPDATE artists
SET name = CASE WHEN 'name' = ANY(edited_fields) THEN name ELSE @name END,
    sort_name = CASE WHEN 'sort_name' = ANY(edited_fields) THEN sort_name ELSE @sort_name END,
    type = @type, disambiguation = @disambiguation, country = @country,
    begin_date = sqlc.narg(begin_date)::text, end_date = sqlc.narg(end_date)::text, ended = @ended,
    bio_text = CASE WHEN 'bio' <> ALL(edited_fields) AND (@complete::boolean OR @bio_text::text <> '') THEN @bio_text::text ELSE bio_text END,
    bio_source_url = CASE WHEN 'bio' <> ALL(edited_fields) AND (@complete::boolean OR @bio_text::text <> '') THEN @bio_source_url::text ELSE bio_source_url END,
    bio_license = CASE WHEN 'bio' <> ALL(edited_fields) AND (@complete::boolean OR @bio_text::text <> '') THEN @bio_license::text ELSE bio_license END,
    details_due_at = CASE WHEN @complete::boolean THEN NULL ELSE details_due_at END
WHERE id = @id;

-- name: DeleteArtistLinks :exec
DELETE FROM artist_links WHERE artist_id = @artist_id;

-- name: InsertArtistLink :exec
INSERT INTO artist_links (artist_id, position, type, url)
VALUES (@artist_id, @position, @type, @url);
