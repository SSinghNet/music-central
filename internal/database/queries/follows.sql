-- name: FollowUser :exec
INSERT INTO follows (follower_id, followed_id) VALUES (@follower_id, @followed_id) ON CONFLICT DO NOTHING;

-- name: UnfollowUser :exec
DELETE FROM follows WHERE follower_id = @follower_id AND followed_id = @followed_id;

-- name: FollowState :one
SELECT EXISTS (SELECT 1 FROM follows AS mine WHERE mine.follower_id = @user_id AND mine.followed_id = @other_id) AS following,
       EXISTS (SELECT 1 FROM follows AS theirs WHERE theirs.follower_id = @other_id AND theirs.followed_id = @user_id) AS followed_by;

-- name: ListFollowingIDs :many
SELECT followed_id AS id, (count(*) OVER ())::integer AS total
FROM follows
WHERE follower_id = @user_id
ORDER BY created_at DESC, followed_id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ListFollowerIDs :many
SELECT follower_id AS id, (count(*) OVER ())::integer AS total
FROM follows
WHERE followed_id = @user_id
ORDER BY created_at DESC, follower_id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ReviewsByID :many
SELECT id, user_id, release_id, score, text_markdown, created_at, updated_at FROM reviews WHERE id = ANY(@ids::uuid[]);
