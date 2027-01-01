-- name: MarkListened :exec
WITH heard AS (DELETE FROM to_listen WHERE to_listen.user_id = @user_id AND to_listen.release_id = @release_id)
INSERT INTO listened (user_id, release_id) VALUES (@user_id, @release_id) ON CONFLICT DO NOTHING;

-- name: UnmarkListened :execrows
DELETE FROM listened WHERE user_id = @user_id AND release_id = @release_id;

-- name: ListListened :many
SELECT coalesce(marks.release_id, reviewed.reviewed_id)::uuid AS release_id,
       coalesce(marks.marked_at, reviewed.created_at)::timestamptz AS listened_at,
       (reviewed.reviewed_id IS NOT NULL)::boolean AS reviewed,
       (marks.release_id IS NOT NULL)::boolean AS marked,
       (count(*) OVER ())::integer AS total
FROM (SELECT listened.release_id, listened.marked_at FROM listened WHERE listened.user_id = @user_id) AS marks
FULL JOIN (SELECT reviews.release_id AS reviewed_id, reviews.created_at FROM reviews WHERE reviews.user_id = @user_id) AS reviewed
    ON reviewed.reviewed_id = marks.release_id
ORDER BY listened_at DESC, release_id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ListenedAt :many
SELECT releases.id AS release_id, listened.marked_at, reviews.created_at AS reviewed_at, to_listen.saved_at
FROM releases
LEFT JOIN listened ON listened.release_id = releases.id AND listened.user_id = @user_id
LEFT JOIN reviews ON reviews.release_id = releases.id AND reviews.user_id = @user_id
LEFT JOIN to_listen ON to_listen.release_id = releases.id AND to_listen.user_id = @user_id
WHERE releases.id = ANY(@release_ids::uuid[]);

-- name: CopyListened :exec
INSERT INTO listened (user_id, release_id, marked_at)
SELECT listened.user_id, @to_release_id, listened.marked_at
FROM listened
WHERE listened.release_id = @from_release_id
ON CONFLICT (user_id, release_id) DO UPDATE SET marked_at = greatest(listened.marked_at, excluded.marked_at);

-- name: DeleteReleaseListened :exec
DELETE FROM listened WHERE release_id = @release_id;

-- name: CountListened :one
SELECT count(*)::integer
FROM (SELECT listened.release_id FROM listened WHERE listened.user_id = @user_id
      UNION
      SELECT reviews.release_id FROM reviews WHERE reviews.user_id = @user_id) AS releases;
