package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	jobStart = "2026-12-27T08:00:00Z"
	jobEnd   = "2026-12-27T08:05:00Z"
	jobLater = "2026-12-27T08:06:00Z"
)

func scrapeJobMessage(changes map[string]any) []byte {
	return encode(map[string]any{
		"job_id": "job-1", "status": "completed", "pages": 3, "published": 40, "errors": 2, "timestamp": jobEnd,
		"sources": []map[string]any{{"source": "Pitchfork", "published": 40, "failed_fetches": 1, "error": "status 503"}, {"source": "NPR"}},
	}, changes)
}

func startedJob(changes map[string]any) []byte {
	message := map[string]any{"status": "started", "published": 0, "errors": 0, "timestamp": jobStart, "sources": nil}
	for name, value := range changes {
		message[name] = value
	}
	return scrapeJobMessage(message)
}

func (h *harness) scrapeJobs() []db.ScrapeJob {
	h.t.Helper()
	rows, err := h.queries.ListScrapeJobs(h.t.Context(), db.ListScrapeJobsParams{RowLimit: 1000})
	if err != nil {
		h.t.Fatal(err)
	}
	var jobs []db.ScrapeJob
	for _, row := range rows {
		jobs = append(jobs, row.ScrapeJob)
	}
	return jobs
}

func instant(at *time.Time) string {
	if at == nil {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

func TestScrapeJobMessagesInAnyOrder(t *testing.T) {
	started, finished := startedJob(nil), scrapeJobMessage(nil)
	failed := scrapeJobMessage(map[string]any{"status": "failed", "error": "canceled", "timestamp": jobLater, "sources": nil})
	for name, test := range map[string]struct {
		messages           [][]byte
		status, start, end string
	}{
		"only started":               {[][]byte{started}, "started", jobStart, ""},
		"only finished":              {[][]byte{finished}, "completed", "", jobEnd},
		"in order":                   {[][]byte{started, finished}, "completed", jobStart, jobEnd},
		"started arrives late":       {[][]byte{finished, started}, "completed", jobStart, jobEnd},
		"everything repeated":        {[][]byte{started, started, finished, finished, started}, "completed", jobStart, jobEnd},
		"later start is ignored":     {[][]byte{started, finished, startedJob(map[string]any{"timestamp": jobLater})}, "completed", jobStart, jobEnd},
		"newer result replaces":      {[][]byte{started, finished, failed}, "failed", jobStart, jobLater},
		"older result is left aside": {[][]byte{started, failed, finished}, "failed", jobStart, jobLater},
	} {
		t.Run(name, func(t *testing.T) {
			h := start(t)
			for _, message := range test.messages {
				h.consume(TopicScrapeJobs, "job-1", message)
			}
			jobs := h.scrapeJobs()
			if len(jobs) != 1 || jobs[0].Status != test.status || instant(jobs[0].StartedAt) != test.start || instant(jobs[0].FinishedAt) != test.end || jobs[0].Pages != 3 {
				t.Fatalf("jobs = %+v", jobs)
			}
			if test.status == "completed" && (jobs[0].Published != 40 || jobs[0].Errors != 2 || !strings.Contains(string(jobs[0].Sources), "status 503")) {
				t.Errorf("job = %+v", jobs[0])
			}
			if test.status != "completed" && string(jobs[0].Sources) != "[]" {
				t.Errorf("sources = %s", jobs[0].Sources)
			}
		})
	}
}

func TestScrapeJobMessageWithoutSources(t *testing.T) {
	h := start(t)
	var fields map[string]any
	if err := json.Unmarshal(scrapeJobMessage(nil), &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "sources")
	delete(fields, "job_id")
	h.consume(TopicScrapeJobs, "from-the-key", encode(fields, nil))
	if jobs := h.scrapeJobs(); len(jobs) != 1 || jobs[0].ID != "from-the-key" || string(jobs[0].Sources) != "[]" {
		t.Errorf("jobs = %+v", jobs)
	}
}

func TestMalformedScrapeJobMessagesAreSkipped(t *testing.T) {
	h := start(t)
	for name, message := range map[string][]byte{
		"not json":           []byte("{oops"),
		"empty":              nil,
		"json null":          []byte("null"),
		"a list":             []byte("[]"),
		"unknown status":     scrapeJobMessage(map[string]any{"status": "paused"}),
		"no timestamp":       scrapeJobMessage(map[string]any{"timestamp": nil}),
		"bad timestamp":      scrapeJobMessage(map[string]any{"timestamp": "yesterday"}),
		"after year 9999":    scrapeJobMessage(map[string]any{"timestamp": "9999-12-31T23:59:59-05:00"}),
		"before year 1":      scrapeJobMessage(map[string]any{"timestamp": "0000-06-01T00:00:00Z"}),
		"far in the future":  scrapeJobMessage(map[string]any{"timestamp": "9000-01-01T00:00:00Z"}),
		"null in the ID":     scrapeJobMessage(map[string]any{"job_id": "a\x00b"}),
		"very long ID":       scrapeJobMessage(map[string]any{"job_id": strings.Repeat("x", 5000)}),
		"negative count":     scrapeJobMessage(map[string]any{"published": -1}),
		"too many pages":     scrapeJobMessage(map[string]any{"pages": 1 << 40}),
		"unnamed source":     scrapeJobMessage(map[string]any{"sources": []map[string]any{{"published": 1}}}),
		"sources not a list": scrapeJobMessage(map[string]any{"sources": "Pitchfork"}),
	} {
		if err := h.Consume(t.Context(), TopicScrapeJobs, []byte("key"), message); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := h.Consume(t.Context(), TopicScrapeJobs, nil, scrapeJobMessage(map[string]any{"job_id": nil})); err != nil {
		t.Errorf("no ID: %v", err)
	}
	h.counts(map[string]int{"scrape_jobs": 0, "pending_items": 0})

	h.consume(TopicScrapeJobs, "job-1", scrapeJobMessage(map[string]any{"error": "a\x00b", "sources": []map[string]any{{"source": "N\x00PR", "error": "c\x00d"}}}))
	if jobs := h.scrapeJobs(); len(jobs) != 1 || jobs[0].Error != "ab" || !strings.Contains(string(jobs[0].Sources), `"NPR"`) {
		t.Errorf("jobs = %+v", jobs)
	}
}

func TestDatabaseFailureDoesNotSkipAScrapeJob(t *testing.T) {
	h := start(t)
	h.pool.Close()
	if err := h.Consume(t.Context(), TopicScrapeJobs, []byte("job-1"), scrapeJobMessage(nil)); err == nil {
		t.Error("a job that could not be stored was reported as done")
	}
}

func TestOnlyTheNewestScrapeJobsAreKept(t *testing.T) {
	h := start(t)
	first := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	message := func(i int) []byte {
		return scrapeJobMessage(map[string]any{"job_id": fmt.Sprintf("job-%d", i), "timestamp": first.Add(time.Duration(i) * time.Hour)})
	}
	const extra = 3
	for i := range keptScrapeJobs + extra {
		h.consume(TopicScrapeJobs, "", message(i))
	}
	h.consume(TopicScrapeJobs, "", message(0))
	h.consume(TopicScrapeJobs, "", startedJob(map[string]any{"job_id": "job-1", "timestamp": first}))
	jobs := h.scrapeJobs()
	if len(jobs) != keptScrapeJobs || jobs[0].ID != fmt.Sprintf("job-%d", keptScrapeJobs+extra-1) || jobs[len(jobs)-1].ID != fmt.Sprintf("job-%d", extra) {
		t.Errorf("%d jobs from %s to %s", len(jobs), jobs[0].ID, jobs[len(jobs)-1].ID)
	}
}

func TestMalformedScrapeJobDoesNotBlockItsPartition(t *testing.T) {
	h, k := start(t), startKafka(t)
	k.publish(TopicScrapeJobs, "job-1", []byte("{oops"))
	k.publish(TopicScrapeJobs, "job-1", scrapeJobMessage(nil))
	k.run(h.Worker)
	eventually(t, "both offsets", func() bool { return k.committed() == 2 })
	h.counts(map[string]int{"scrape_jobs": 1, "pending_items": 0})
}

func TestScrapeJobsTopicMayAppearLater(t *testing.T) {
	h, k := start(t), startKafkaWith(t, TopicReleases, TopicLegacyAlbums)
	lag, err := NewLag(k.ListenAddrs())
	if err != nil {
		t.Fatal(err)
	}
	defer lag.Close()
	k.publish(TopicReleases, "event-1", scraped(nil))
	got, err := lag.Lag(t.Context())
	if err != nil || len(got) != 3 || got[0].GetMessages() != 1 || got[2].GetTopic() != TopicScrapeJobs || got[2].GetMessages() != 0 {
		t.Fatalf("lag = %v, %v", got, err)
	}
	k.run(h.Worker)
	eventually(t, "the release", func() bool { return k.committed() == 1 })
	if _, err := kadm.NewClient(k.client).CreateTopic(t.Context(), 1, 1, nil, TopicScrapeJobs); err != nil {
		t.Fatal(err)
	}
	k.publish(TopicScrapeJobs, "job-1", scrapeJobMessage(nil))
	eventually(t, "the job", func() bool { return databasetest.Count(t, h.pool, "scrape_jobs") == 1 })
}

func TestABacklogInOneTopicDoesNotHoldUpTheOthers(t *testing.T) {
	h, k := start(t), startKafka(t)
	k.publish(TopicReleases, "warm-up", scraped(map[string]any{"id": "warm-up"}))
	k.publish(TopicLegacyAlbums, "411", legacy(map[string]any{"legacy_id": 411}))
	k.publish(TopicScrapeJobs, "warm-up", scrapeJobMessage(map[string]any{"job_id": "warm-up"}))
	k.run(h.Worker)
	eventually(t, "the consumers", func() bool { return k.committed() == 3 })

	var lookups atomic.Int32
	h.metadata.mu.Lock()
	h.metadata.match = func(ctx context.Context, _ *metadatav1.MatchReleaseRequest) (*metadatav1.ReleaseMatch, error) {
		lookups.Add(1)
		select {
		case <-ctx.Done():
		case <-time.After(20 * time.Millisecond):
		}
		return albumMatch, ctx.Err()
	}
	h.metadata.mu.Unlock()
	const backlog = 500
	var records []*kgo.Record
	for i := range backlog {
		id := fmt.Sprintf("event-%d", i)
		records = append(records, &kgo.Record{Topic: TopicReleases, Key: []byte(id), Value: scraped(map[string]any{"id": id})})
	}
	if err := k.client.ProduceSync(t.Context(), records...).FirstErr(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the backlog to start", func() bool { return lookups.Load() > 3 })
	k.publish(TopicScrapeJobs, "job-1", scrapeJobMessage(nil))
	k.publish(TopicLegacyAlbums, "412", legacy(nil))
	eventually(t, "the other topics", func() bool {
		return databasetest.Count(t, h.pool, "scrape_jobs") == 2 && databasetest.Count(t, h.pool, "legacy_albums") == 2
	})
	if done := databasetest.Count(t, h.pool, "new_music"); done > backlog/2 {
		t.Errorf("the other topics waited for %d releases", done)
	}
}

func TestImportsAreMarkedAsBackgroundWork(t *testing.T) {
	h := start(t)
	h.consume(TopicReleases, "event-1", scraped(nil))
	h.metadata.answer(trackMatch, nil)
	h.consume(TopicReleases, "event-2", scraped(map[string]any{"id": "event-2", "release_type": "track"}))
	h.describe(true)
	for _, call := range []string{"match", "release", "track", "artist"} {
		if got := h.metadata.priorities[call]; len(got) != 1 || got[0] != "background" {
			t.Errorf("%s was sent with priority %q", call, got)
		}
	}
	h.metadata.answer(nil, nil)
	h.consume(TopicReleases, "event-3", scraped(map[string]any{"id": "event-3"}))
	h.metadata.priorities = nil
	h.retry()
	if got := h.metadata.priorities["match"]; len(got) != 1 || got[0] != "background" {
		t.Errorf("a retry was sent with priority %q", got)
	}
}
