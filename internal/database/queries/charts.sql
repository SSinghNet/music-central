-- name: Chart :many
SELECT releases.id, avg(reviews.score)::double precision AS average_score, count(*)::integer AS review_count,
       (rank() OVER (ORDER BY avg(reviews.score) DESC, count(*) DESC))::integer AS rank, (count(*) OVER ())::integer AS total
FROM releases
JOIN reviews ON reviews.release_id = releases.id
WHERE releases.release_date::text COLLATE "C" LIKE @year::text || '%'
  AND (releases.type IN ('track', 'single')) = @tracks::boolean
GROUP BY releases.id
ORDER BY avg(reviews.score) DESC, count(*) DESC, releases.title_search, releases.id
LIMIT @row_limit OFFSET @row_offset;

-- name: ChartYears :many
SELECT DISTINCT left(releases.release_date::text, 4)::integer AS year
FROM releases
WHERE releases.release_date IS NOT NULL
  AND (releases.type IN ('track', 'single')) = @tracks::boolean
  AND EXISTS (SELECT 1 FROM reviews WHERE reviews.release_id = releases.id)
ORDER BY year DESC;
