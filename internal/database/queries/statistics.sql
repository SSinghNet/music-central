-- name: ReviewTotals :one
SELECT count(*)::integer AS review_count, coalesce(avg(reviews.score), 0)::double precision AS average_score,
       (SELECT count(DISTINCT release_artists.artist_id)
        FROM reviews AS credited
        JOIN release_artists ON release_artists.release_id = credited.release_id
        WHERE credited.user_id = @user_id AND credited.created_at >= @from_time AND credited.created_at < @to_time)::integer AS artist_count
FROM reviews
WHERE reviews.user_id = @user_id AND reviews.created_at >= @from_time AND reviews.created_at < @to_time;

-- name: ReviewScoreRanges :many
SELECT least(score / 10, 9)::integer AS score_range, count(*)::integer AS review_count
FROM reviews
WHERE user_id = @user_id AND created_at >= @from_time AND created_at < @to_time
GROUP BY score_range
ORDER BY score_range;

-- name: ReviewMonths :many
SELECT extract(month FROM created_at AT TIME ZONE 'UTC')::integer AS month, count(*)::integer AS review_count, avg(score)::double precision AS average_score
FROM reviews
WHERE user_id = @user_id AND created_at >= @from_time AND created_at < @to_time
GROUP BY month
ORDER BY month;

-- name: ReviewYears :many
SELECT DISTINCT extract(year FROM created_at AT TIME ZONE 'UTC')::integer AS year FROM reviews WHERE user_id = @user_id ORDER BY year DESC;

-- name: ReviewedDecades :many
SELECT (left(releases.release_date::text, 3)::integer * 10)::integer AS decade, count(*)::integer AS review_count, avg(reviews.score)::double precision AS average_score
FROM reviews
JOIN releases ON releases.id = reviews.release_id
WHERE reviews.user_id = @user_id AND reviews.created_at >= @from_time AND reviews.created_at < @to_time AND releases.release_date IS NOT NULL
GROUP BY decade
ORDER BY decade;

-- name: ReviewedTags :many
SELECT tags.id, count(*)::integer AS review_count, avg(reviews.score)::double precision AS average_score
FROM reviews
JOIN release_tags ON release_tags.release_id = reviews.release_id
JOIN tags ON tags.id = release_tags.tag_id
WHERE reviews.user_id = @user_id AND reviews.created_at >= @from_time AND reviews.created_at < @to_time
GROUP BY tags.id
ORDER BY count(*) DESC, avg(reviews.score) DESC, search_text(tags.name), tags.id
LIMIT @row_limit;

-- name: ReviewedRecordLabels :many
SELECT record_labels.id, count(*)::integer AS review_count, avg(reviews.score)::double precision AS average_score
FROM reviews
JOIN release_record_labels ON release_record_labels.release_id = reviews.release_id
JOIN record_labels ON record_labels.id = release_record_labels.record_label_id
WHERE reviews.user_id = @user_id AND reviews.created_at >= @from_time AND reviews.created_at < @to_time
GROUP BY record_labels.id
ORDER BY count(*) DESC, avg(reviews.score) DESC, record_labels.name_search, record_labels.id
LIMIT @row_limit;

-- name: ReviewedArtists :many
SELECT artists.id, count(*)::integer AS review_count, avg(reviews.score)::double precision AS average_score
FROM reviews
JOIN (SELECT DISTINCT release_artists.release_id, release_artists.artist_id
      FROM release_artists
      WHERE release_artists.release_id IN (SELECT mine.release_id FROM reviews AS mine WHERE mine.user_id = @user_id)) AS credits
    ON credits.release_id = reviews.release_id
JOIN artists ON artists.id = credits.artist_id
WHERE reviews.user_id = @user_id AND reviews.created_at >= @from_time AND reviews.created_at < @to_time
GROUP BY artists.id
ORDER BY count(*) DESC, avg(reviews.score) DESC, search_text(artists.name), artists.id
LIMIT @row_limit;

-- name: ExtremeReviews :many
SELECT ranked.id, (ranked.place <= (ranked.total + 1) / 2)::boolean AS is_high
FROM (
    SELECT reviews.id, row_number() OVER (ORDER BY reviews.score DESC, reviews.created_at DESC, reviews.id DESC) AS place, count(*) OVER () AS total
    FROM reviews
    WHERE reviews.user_id = @user_id AND reviews.created_at >= @from_time AND reviews.created_at < @to_time
) AS ranked
WHERE ranked.place <= least(@most::integer, (ranked.total + 1) / 2) OR ranked.place > ranked.total - least(@most::integer, ranked.total / 2)
ORDER BY ranked.place;
