package ingest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	keptScrapeJobs     = 500
	scrapeJobStarted   = "started"
	farthestClockError = 24 * time.Hour
)

type scrapeSource struct {
	Source        string `json:"source"`
	Published     int64  `json:"published"`
	FailedFetches int64  `json:"failed_fetches"`
	Error         string `json:"error"`
}

type scrapeJob struct {
	JobID     string         `json:"job_id"`
	Status    string         `json:"status"`
	Pages     int32          `json:"pages"`
	Published int64          `json:"published"`
	Errors    int64          `json:"errors"`
	Error     string         `json:"error"`
	Timestamp time.Time      `json:"timestamp"`
	Sources   []scrapeSource `json:"sources"`
}

func decodeScrapeJob(key string, payload []byte) (*scrapeJob, error) {
	var job scrapeJob
	if err := json.Unmarshal(payload, &job); err != nil {
		return nil, err
	}
	job.JobID = cmp.Or(job.JobID, key)
	if job.JobID == "" || len(job.JobID) > longestKey || job.JobID != api.Printable(job.JobID) {
		return nil, errors.New("job_id is missing or not valid")
	}
	switch job.Status {
	case scrapeJobStarted, "completed", "failed":
	default:
		return nil, fmt.Errorf("unknown status %q", job.Status)
	}
	if !isUsable(job.Timestamp) || time.Until(job.Timestamp) > farthestClockError {
		return nil, errors.New("timestamp is missing or out of range")
	}
	if min(int64(job.Pages), job.Published, job.Errors) < 0 {
		return nil, errors.New("a count is negative")
	}
	for i, source := range job.Sources {
		if strings.TrimSpace(source.Source) == "" {
			return nil, errors.New("a source has no name")
		}
		if min(source.Published, source.FailedFetches) < 0 {
			return nil, errors.New("a count is negative")
		}
		job.Sources[i].Source, job.Sources[i].Error = api.Printable(source.Source), api.Printable(source.Error)
	}
	job.Error = api.Printable(job.Error)
	return &job, nil
}

func (w *Worker) recordScrapeJob(ctx context.Context, key string, value []byte) error {
	err := w.tryScrapeJob(ctx, key, value)
	if errors.Is(err, api.ErrPanic) {
		log.Printf("ingest: skipped a %s message with key %q: %v%s", TopicScrapeJobs, key, err, api.Stack(err))
		return nil
	}
	return err
}

func (w *Worker) tryScrapeJob(ctx context.Context, key string, value []byte) (err error) {
	defer api.RecoverTo(&err)
	job, err := decodeScrapeJob(key, value)
	if err != nil {
		log.Printf("ingest: skipped a malformed %s message with key %q: %v", TopicScrapeJobs, key, err)
		return nil
	}
	err = w.saveScrapeJob(ctx, job)
	if isDataException(err) {
		log.Printf("ingest: skipped scrape job %q, which cannot be stored: %v", job.JobID, err)
		return nil
	}
	return err
}

func (w *Worker) saveScrapeJob(ctx context.Context, job *scrapeJob) error {
	sources, err := json.Marshal(append([]scrapeSource{}, job.Sources...))
	if err != nil {
		return err
	}
	return database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
		if job.Status == scrapeJobStarted {
			err = q.SaveStartedScrapeJob(ctx, db.SaveStartedScrapeJobParams{
				ID: job.JobID, Pages: job.Pages, Published: job.Published, Errors: job.Errors, Error: job.Error, Sources: sources, StartedAt: job.Timestamp,
			})
		} else {
			err = q.SaveFinishedScrapeJob(ctx, db.SaveFinishedScrapeJobParams{
				ID: job.JobID, Status: job.Status, Pages: job.Pages, Published: job.Published, Errors: job.Errors, Error: job.Error,
				Sources: sources, FinishedAt: job.Timestamp,
			})
		}
		if err != nil {
			return err
		}
		return q.DeleteOldScrapeJobs(ctx, keptScrapeJobs)
	})
}
