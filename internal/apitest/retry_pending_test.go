package apitest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/ingest"
)

func (a *adminAPI) addEscalated(kind, topic, key, payload string) string {
	a.t.Helper()
	return a.addPending(db.InsertPendingItemParams{Kind: kind, Status: "escalated", Topic: topic, MessageKey: key, Payload: []byte(payload), RetryCount: 3})
}

func TestAdminRetriesEveryEscalatedRelease(t *testing.T) {
	for name, test := range map[string]struct {
		body    object
		retried []string
	}{
		"all":            {object{}, []string{"NPR", "NPR too", "Pitchfork", "old site", "seeded"}},
		"no sources":     {object{"sources": []string{}}, []string{"NPR", "NPR too", "Pitchfork", "old site", "seeded"}},
		"one source":     {object{"sources": []string{"NPR"}}, []string{"NPR", "NPR too"}},
		"two sources":    {object{"sources": []string{"NPR", "Stereogum"}}, []string{"NPR", "NPR too", "seeded"}},
		"unknown source": {object{"sources": []string{"Nobody"}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := startAdmin(t, nil)
			ids := map[string]string{
				"NPR":       a.addEscalated("unmatched_release", "releases", "a", `{"source": "NPR"}`),
				"NPR too":   a.addEscalated("unmatched_release", "releases", "b", `{"source": "NPR"}`),
				"Pitchfork": a.addEscalated("unmatched_release", "releases", "c", `{"source": "Pitchfork"}`),
				"old site":  a.addEscalated("unmatched_release", "legacy-albums", "5", `{"source": "NPR but ignored"}`),
				"seeded":    a.findPending(`Untitled 7"`),
				"no score":  a.addEscalated("review_without_score", "legacy-albums", "6", `{}`),
			}
			a.Change(func(ctx context.Context, q *db.Queries) error {
				_, err := q.ParkMalformed(ctx, db.ParkMalformedParams{ID: uuid.New(), Topic: "releases", MessageKey: "d", Payload: []byte(`{"source": "NPR"}`)})
				return err
			})
			dismissed := a.addEscalated("unmatched_release", "releases", "e", `{"source": "NPR"}`)
			a.do(200, "POST", "pending/"+dismissed+"/dismiss", nil)

			before := map[string]databasetest.PendingItem{}
			for _, item := range databasetest.PendingItems(t, a.Pool) {
				before[item.ID.String()] = item
			}
			equal(t, "retried count", a.do(200, "POST", "pending/retry", test.body).Get("retried_count"), len(test.retried))
			expected := map[string]bool{}
			for _, key := range test.retried {
				expected[ids[key]] = true
			}
			for _, item := range databasetest.PendingItems(t, a.Pool) {
				id := item.ID.String()
				if !expected[id] {
					equal(t, "untouched item", item, before[id])
					continue
				}
				got := a.do(200, "GET", "pending/"+id, nil)
				if item.Status != "retrying" || item.RetryCount != 0 || time.Since(a.Time(got.Text("item.next_retry_at"))).Abs() > time.Minute {
					t.Errorf("retried item = %s", got.Raw)
				}
			}
			equal(t, "second time", a.do(200, "POST", "pending/retry", test.body).Get("retried_count"), 0)
		})
	}
}

func TestAdminRetryRejectsBadSources(t *testing.T) {
	a := startAdmin(t, nil)
	a.ExpectError(invalidArgument, "sources", "POST", "/v1/admin/pending/retry", a.token, object{"sources": []string{"a\x00b"}})
	a.ExpectError(invalidArgument, "sources", "GET", "/v1/admin/pending?sources=a%00b", a.token, nil)
}

func (a *adminAPI) consumeScrapeJob(message string) {
	a.t.Helper()
	worker := ingest.NewWorker(a.Pool, a.metadata, ingest.Completer{}, ingest.DefaultTiming)
	if err := worker.Consume(a.t.Context(), ingest.TopicScrapeJobs, nil, []byte(message)); err != nil {
		a.t.Fatal(err)
	}
}

func TestAdminListsScrapeJobs(t *testing.T) {
	a := startAdmin(t, nil)
	if got := a.do(200, "GET", "scrape-jobs", nil); got.Len("jobs") != 0 || got.Get("jobs") == nil {
		t.Errorf("without jobs = %s", got.Raw)
	}
	a.consumeScrapeJob(`{"job_id": "old", "status": "failed", "pages": 2, "error": "canceled", "timestamp": "2026-12-25T08:01:00Z"}`)
	a.consumeScrapeJob(`{"job_id": "done", "status": "started", "pages": 3, "timestamp": "2026-12-26T08:00:00Z"}`)
	a.consumeScrapeJob(`{"job_id": "done", "status": "completed", "pages": 3, "published": 41, "errors": 2, "timestamp": "2026-12-26T08:05:00Z",
		"sources": [{"source": "Pitchfork", "published": 41, "failed_fetches": 0}, {"source": "NPR", "published": 0, "failed_fetches": 2, "error": "status 503"}]}`)
	runningSince := time.Now().UTC().Format(time.RFC3339)
	a.consumeScrapeJob(`{"job_id": "running", "status": "started", "pages": 3, "timestamp": "` + runningSince + `"}`)

	got := a.do(200, "GET", "scrape-jobs", nil)
	equal(t, "jobs", texts(items(got, "jobs"), "id"), []string{"running", "done", "old"})
	for path, want := range map[string]any{
		"jobs.0.status": "SCRAPE_JOB_STATUS_STARTED", "jobs.0.started_at": runningSince, "jobs.0.finished_at": nil,
		"jobs.1.status": "SCRAPE_JOB_STATUS_COMPLETED", "jobs.1.pages": 3, "jobs.1.published": "41", "jobs.1.errors": "2",
		"jobs.1.started_at": "2026-12-26T08:00:00Z", "jobs.1.finished_at": "2026-12-26T08:05:00Z",
		"jobs.1.sources.0.source": "Pitchfork", "jobs.1.sources.0.published": "41", "jobs.1.sources.1.failed_fetches": "2", "jobs.1.sources.1.error": "status 503",
		"jobs.2.status": "SCRAPE_JOB_STATUS_FAILED", "jobs.2.error": "canceled", "jobs.2.started_at": nil, "jobs.2.finished_at": "2026-12-25T08:01:00Z",
	} {
		equal(t, path, got.Get(path), want)
	}
	equal(t, "sources of an old message", got.Len("jobs.2.sources"), 0)
	equal(t, "jobs in pages of 2", texts(a.Walk("/v1/admin/scrape-jobs", "jobs", a.token, 2), "id"), []string{"running", "done", "old"})
	a.ExpectError(invalidArgument, "page_size", "GET", "/v1/admin/scrape-jobs?page_size=-1", a.token, nil)
	a.ExpectError(invalidArgument, "page_token", "GET", "/v1/admin/scrape-jobs?page_token=x", a.token, nil)
}

func TestLookupsForAPersonAreNotBackgroundWork(t *testing.T) {
	a := startAdmin(t, nil)
	loveless := a.Release("loveless")
	a.do(200, "GET", "pending/"+a.findPending(`Untitled 7"`), nil)
	a.do(200, "GET", "metadata/search?q=x", nil)
	a.do(200, "POST", "releases", adminGroup(adminNewGroup))
	a.do(200, "GET", "releases/"+loveless+"/metadata-diff", nil)
	a.changeLoveless()
	a.do(200, "POST", "releases/"+loveless+"/metadata-diff/apply", object{"fields": []string{"title"}})
	a.do(200, "POST", "pending/"+a.findPending("Unreleased Demo")+"/resolve", object{"musicbrainz": object{"recording_id": adminNewRecording}})
	a.do(200, "POST", "releases/"+a.Release("dummy")+"/rematch", adminGroup(adminNewGroup))
	if a.metadata.lookups < 7 || a.metadata.background != 0 {
		t.Errorf("%d of %d lookups were sent as background work", a.metadata.background, a.metadata.lookups)
	}
	a.metadata.fail(8, "too many requests")
	equal(t, "status when music-metadata is busy", a.Call("POST", "/v1/admin/releases", a.token, adminGroup(adminNewGroup)).Status, 503)
}
