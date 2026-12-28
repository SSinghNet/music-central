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

-- name: ListFeed :many
SELECT activity.id, activity.created_at, activity.is_review
FROM (
    SELECT newest_reviews.id, newest_reviews.created_at, true AS is_review
    FROM follows
    CROSS JOIN LATERAL (
        SELECT reviews.id, reviews.created_at
        FROM reviews
        WHERE reviews.user_id = follows.followed_id AND (reviews.created_at, reviews.id) < (@before_time::timestamptz, @before_id::uuid)
        ORDER BY reviews.created_at DESC, reviews.id DESC
        LIMIT @row_limit
    ) AS newest_reviews
    WHERE follows.follower_id = @user_id
    UNION ALL
    SELECT newest_lists.id, newest_lists.created_at, false AS is_review
    FROM follows
    CROSS JOIN LATERAL (
        SELECT lists.id, lists.created_at
        FROM lists
        WHERE lists.user_id = follows.followed_id AND (lists.created_at, lists.id) < (@before_time::timestamptz, @before_id::uuid)
          AND EXISTS (SELECT 1 FROM list_items WHERE list_items.list_id = lists.id)
        ORDER BY lists.created_at DESC, lists.id DESC
        LIMIT @row_limit
    ) AS newest_lists
    WHERE follows.follower_id = @user_id
) AS activity
ORDER BY activity.created_at DESC, activity.id DESC
LIMIT @row_limit;

-- name: ReviewsByID :many
SELECT id, user_id, release_id, score, text_markdown, created_at, updated_at FROM reviews WHERE id = ANY(@ids::uuid[]);
