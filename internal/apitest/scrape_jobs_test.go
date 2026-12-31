package apitest

import (
	"context"
	"testing"
	"time"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
)

func TestAScrapeJobThatNeverReportedItsEndIsShownAsFailed(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	databasetest.DeleteScrapeJobs(t, api.Pool)
	now := time.Now()
	begin := func(id string, at time.Time) {
		api.Change(func(ctx context.Context, q *db.Queries) error {
			return q.SaveStartedScrapeJob(ctx, db.SaveStartedScrapeJobParams{ID: id, Pages: 1, Sources: []byte("[]"), StartedAt: at})
		})
	}
	finish := func(id string, at time.Time) {
		api.Change(func(ctx context.Context, q *db.Queries) error {
			return q.SaveFinishedScrapeJob(ctx, db.SaveFinishedScrapeJobParams{ID: id, Status: "completed", Pages: 1, Published: 7, Sources: []byte("[]"), FinishedAt: at})
		})
	}
	admin := api.Login("admin")
	expect := func(when string, want ...string) {
		t.Helper()
		jobs := api.Items("/v1/admin/scrape-jobs", "jobs", admin)
		equal(t, "jobs "+when, texts(jobs, "id"), want[:len(want)/2])
		equal(t, "statuses "+when, texts(jobs, "status"), want[len(want)/2:])
		for _, job := range jobs {
			equal(t, "error of "+job.Text("id"), job.Text("error") != "", job.Text("status") == failed)
		}
	}
	begin("lost", now.Add(-25*time.Hour))
	expect("after a day", "lost", failed)
	begin("first", now.Add(-2*time.Hour))
	expect("while the first runs", "first", "lost", started, failed)
	begin("second", now.Add(-time.Hour))
	expect("while the second runs", "second", "first", "lost", started, failed, failed)
	finish("second", now)
	finish("first", now.Add(-90*time.Minute))
	expect("after a late message", "second", "first", "lost", completed, completed, failed)
	page := api.Expect(200, "GET", "/v1/admin/scrape-jobs?page_size=1&page=3", admin, nil)
	equal(t, "status on a later page", page.Text("jobs.0.status"), failed)
}

const (
	started   = "SCRAPE_JOB_STATUS_STARTED"
	completed = "SCRAPE_JOB_STATUS_COMPLETED"
	failed    = "SCRAPE_JOB_STATUS_FAILED"
)
