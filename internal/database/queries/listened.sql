-- name: MarkListened :exec
INSERT INTO listened (user_id, release_id) VALUES (@user_id, @release_id) ON CONFLICT DO NOTHING;

-- name: UnmarkListened :execrows
DELETE FROM listened WHERE user_id = @user_id AND release_id = @release_id;

-- name: ListListened :many
SELECT release_id, marked_at
FROM listened
WHERE user_id = @user_id
ORDER BY marked_at DESC, release_id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CopyListened :exec
INSERT INTO listened (user_id, release_id, marked_at)
SELECT listened.user_id, @to_release_id, listened.marked_at
FROM listened
WHERE listened.release_id = @from_release_id
ON CONFLICT DO NOTHING;

-- name: DeleteReleaseListened :exec
DELETE FROM listened WHERE release_id = @release_id;
