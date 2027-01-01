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
SELECT reviews.id, (count(*) OVER ())::integer AS total
FROM reviews
WHERE release_id = @release_id
ORDER BY created_at DESC, id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ListRecentReviews :many
SELECT reviews.id, (SELECT count(*) FROM reviews AS counted)::integer AS total
FROM reviews
ORDER BY created_at DESC, id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: ListUserReviews :many
SELECT reviews.id, (count(*) OVER ())::integer AS total
FROM reviews
WHERE user_id = @user_id
ORDER BY created_at DESC, id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: UserReleaseReviews :many
SELECT id, release_id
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

-- name: ListReviews :many
WITH people AS MATERIALIZED (
    SELECT users.id, search_text(users.username || ' ' || users.display_name) AS names
    FROM users
    WHERE cardinality(@patterns::text[]) > 0
), matching AS (
    SELECT reviews.id, reviews.created_at
    FROM reviews
    WHERE cardinality(@patterns::text[]) = 0
    UNION ALL
    SELECT reviews.id, reviews.created_at
    FROM reviews
    JOIN people ON people.id = reviews.user_id
    JOIN releases ON releases.id = reviews.release_id
    WHERE cardinality(@patterns::text[]) > 0
      AND (releases.title_search || ' ' || people.names || ' '
           || coalesce((SELECT string_agg(release_artists.name_search, ' ') FROM release_artists WHERE release_artists.release_id = releases.id), ''))
          LIKE ALL(@patterns::text[])
), page AS (
    SELECT matching.id, matching.created_at, (SELECT count(*) FROM matching AS counted)::integer AS total
    FROM matching
    ORDER BY matching.created_at DESC, matching.id DESC
    LIMIT @row_limit OFFSET @row_offset
)
SELECT page.id, page.total
FROM page
ORDER BY page.created_at DESC, page.id DESC;

-- name: ReviewsByID :many
SELECT id, user_id, release_id, score, text_markdown, created_at, updated_at FROM reviews WHERE id = ANY(@ids::uuid[]);

-- name: ReviewExcerpts :many
SELECT id, user_id, release_id, score, left(text_markdown, @longest::integer)::text AS text_markdown, created_at, updated_at,
       (length(text_markdown) > @longest::integer)::boolean AS text_cut
FROM reviews
WHERE id = ANY(@ids::uuid[]);
