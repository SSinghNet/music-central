-- name: PutReview :one
WITH heard AS (DELETE FROM to_listen WHERE to_listen.user_id = @user_id AND to_listen.release_id = @release_id)
INSERT INTO reviews (id, user_id, release_id, score, text_markdown)
VALUES (@id, @user_id, @release_id, @score, @text_markdown)
ON CONFLICT (user_id, release_id) DO UPDATE
SET score = excluded.score, text_markdown = excluded.text_markdown, updated_at = now()
RETURNING id, user_id, release_id, score, text_markdown, created_at, updated_at;

-- name: DeleteUserReleaseReview :execrows
DELETE FROM reviews WHERE user_id = @user_id AND release_id = @release_id;

-- name: DeleteReview :execrows
DELETE FROM reviews WHERE id = @id;

-- name: ListReleaseReviews :many
SELECT sqlc.embed(reviews), (count(*) OVER ())::integer AS total
FROM reviews
WHERE release_id = @release_id
ORDER BY created_at DESC, id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ListUserReviews :many
SELECT sqlc.embed(reviews), (count(*) OVER ())::integer AS total
FROM reviews
WHERE user_id = @user_id
ORDER BY created_at DESC, id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: UserReleaseReviews :many
SELECT id, user_id, release_id, score, text_markdown, created_at, updated_at
FROM reviews
WHERE user_id = @user_id AND release_id = ANY(@release_ids::uuid[]);

-- name: UserChart :many
SELECT releases.id, reviews.score, (rank() OVER (ORDER BY reviews.score DESC))::integer AS rank, (count(*) OVER ())::integer AS total
FROM reviews
JOIN releases ON releases.id = reviews.release_id
WHERE reviews.user_id = @user_id AND left(releases.release_date::text, 4) = @year::text
  AND (releases.type IN ('track', 'single')) = @tracks::boolean
ORDER BY reviews.score DESC, releases.title_search, releases.id
LIMIT @row_limit OFFSET @row_offset;

-- name: UserChartYears :many
SELECT DISTINCT left(releases.release_date::text, 4)::integer AS year
FROM reviews
JOIN releases ON releases.id = reviews.release_id
WHERE reviews.user_id = @user_id AND releases.release_date IS NOT NULL
  AND (releases.type IN ('track', 'single')) = @tracks::boolean
ORDER BY year DESC;
