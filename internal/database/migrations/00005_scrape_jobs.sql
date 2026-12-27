-- +goose Up
CREATE TABLE scrape_jobs (
    id text PRIMARY KEY CHECK (id <> ''),
    status text NOT NULL CHECK (status IN ('started', 'completed', 'failed')),
    pages integer NOT NULL,
    published bigint NOT NULL,
    errors bigint NOT NULL,
    error text NOT NULL,
    sources jsonb NOT NULL,
    started_at timestamptz,
    finished_at timestamptz,
    CHECK (CASE WHEN status = 'started' THEN started_at IS NOT NULL AND finished_at IS NULL ELSE finished_at IS NOT NULL END)
);

-- +goose Down
DROP TABLE scrape_jobs;
