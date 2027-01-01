-- name: SaveStartedScrapeJob :exec
INSERT INTO scrape_jobs (id, status, pages, published, errors, error, sources, started_at)
VALUES (@id, 'started', @pages, @published, @errors, @error, @sources, @started_at::timestamptz)
ON CONFLICT (id) DO UPDATE
SET started_at = excluded.started_at
WHERE scrape_jobs.started_at IS NULL;

-- name: SaveFinishedScrapeJob :exec
INSERT INTO scrape_jobs (id, status, pages, published, errors, error, sources, finished_at)
VALUES (@id, @status, @pages, @published, @errors, @error, @sources, @finished_at::timestamptz)
ON CONFLICT (id) DO UPDATE
SET status = excluded.status, pages = excluded.pages, published = excluded.published, errors = excluded.errors, error = excluded.error,
    sources = excluded.sources, finished_at = excluded.finished_at
WHERE scrape_jobs.finished_at IS NULL OR scrape_jobs.finished_at < excluded.finished_at;

-- name: DeleteOldScrapeJobs :exec
DELETE FROM scrape_jobs
WHERE id IN (
    SELECT old.id FROM scrape_jobs AS old ORDER BY coalesce(old.started_at, old.finished_at) DESC, old.id DESC OFFSET @kept::integer
);

-- name: ListScrapeJobs :many
SELECT sqlc.embed(scrape_jobs),
       (status = 'started' AND (coalesce(started_at, finished_at) < max(coalesce(started_at, finished_at)) OVER ()
           OR started_at < now() - make_interval(secs => @longest_job_seconds::float8)))::boolean AS abandoned,
       (count(*) OVER ())::integer AS total
FROM scrape_jobs
ORDER BY coalesce(started_at, finished_at) DESC, id DESC
LIMIT @row_limit OFFSET @row_offset;
