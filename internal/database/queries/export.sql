-- name: ExportReviews :many
SELECT reviews.id, reviews.score, reviews.text_markdown, reviews.created_at, reviews.updated_at,
       releases.title, releases.type, coalesce(releases.release_date::text, '')::text AS release_date,
       releases.release_group_id, releases.edition_id, releases.recording_id,
       coalesce((SELECT string_agg(release_artists.name || release_artists.join_phrase, '' ORDER BY release_artists.position)
                 FROM release_artists WHERE release_artists.release_id = releases.id), '')::text AS artists
FROM reviews
JOIN releases ON releases.id = reviews.release_id
WHERE reviews.user_id = @user_id AND (reviews.created_at, reviews.id) < (@before_time::timestamptz, @before_id::uuid)
ORDER BY reviews.created_at DESC, reviews.id DESC
LIMIT @row_limit;

-- name: ExportListened :many
SELECT releases.id, heard.listened_at, heard.marked, heard.reviewed,
       releases.title, releases.type, coalesce(releases.release_date::text, '')::text AS release_date,
       releases.release_group_id, releases.edition_id, releases.recording_id,
       coalesce((SELECT string_agg(release_artists.name || release_artists.join_phrase, '' ORDER BY release_artists.position)
                 FROM release_artists WHERE release_artists.release_id = releases.id), '')::text AS artists
FROM (
    SELECT coalesce(marks.release_id, reviewed.reviewed_id)::uuid AS release_id,
           coalesce(marks.marked_at, reviewed.created_at)::timestamptz AS listened_at,
           (marks.release_id IS NOT NULL)::boolean AS marked,
           (reviewed.reviewed_id IS NOT NULL)::boolean AS reviewed
    FROM (SELECT listened.release_id, listened.marked_at FROM listened WHERE listened.user_id = @user_id) AS marks
    FULL JOIN (SELECT reviews.release_id AS reviewed_id, reviews.created_at FROM reviews WHERE reviews.user_id = @user_id) AS reviewed
        ON reviewed.reviewed_id = marks.release_id
) AS heard
JOIN releases ON releases.id = heard.release_id
WHERE (heard.listened_at, releases.id) < (@before_time::timestamptz, @before_id::uuid)
ORDER BY heard.listened_at DESC, releases.id DESC
LIMIT @row_limit;

-- name: ExportLists :many
SELECT id, name, description, created_at, updated_at FROM lists WHERE user_id = @user_id ORDER BY created_at DESC, id DESC;

-- name: ExportListItems :many
SELECT list_items.position, releases.title, releases.type, coalesce(releases.release_date::text, '')::text AS release_date,
       releases.release_group_id, releases.edition_id, releases.recording_id,
       coalesce((SELECT string_agg(release_artists.name || release_artists.join_phrase, '' ORDER BY release_artists.position)
                 FROM release_artists WHERE release_artists.release_id = releases.id), '')::text AS artists,
       list_items.list_id
FROM list_items
JOIN releases ON releases.id = list_items.release_id
WHERE list_items.list_id = ANY(@list_ids::uuid[])
ORDER BY list_items.list_id, list_items.position;
