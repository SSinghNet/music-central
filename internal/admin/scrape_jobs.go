package admin

import (
	"context"
	"encoding/json"
	"strings"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
)

const scrapeStatusPrefix = "SCRAPE_JOB_STATUS_"

func (s *Service) ListScrapeJobs(ctx context.Context, req *pb.ListScrapeJobsRequest) (*pb.ListScrapeJobsResponse, error) {
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	rows, err := s.queries.ListScrapeJobs(ctx, db.ListScrapeJobsParams{RowLimit: page.LimitWithNext(), RowOffset: page.Offset})
	if err != nil {
		return nil, err
	}
	rows, next := api.Cut(rows, page)
	resp := &pb.ListScrapeJobsResponse{NextPageToken: next}
	for _, row := range rows {
		job, err := scrapeJobMessage(row)
		if err != nil {
			return nil, err
		}
		resp.Jobs = append(resp.Jobs, job)
	}
	return resp, nil
}

func scrapeJobMessage(row db.ScrapeJob) (*pb.ScrapeJob, error) {
	job := &pb.ScrapeJob{
		Id: row.ID, Status: pb.ScrapeJobStatus(pb.ScrapeJobStatus_value[scrapeStatusPrefix+strings.ToUpper(row.Status)]),
		Pages: row.Pages, Published: row.Published, Errors: row.Errors, Error: row.Error,
	}
	if row.StartedAt != nil {
		job.StartedAt = timestamppb.New(*row.StartedAt)
	}
	if row.FinishedAt != nil {
		job.FinishedAt = timestamppb.New(*row.FinishedAt)
	}
	var sources []struct {
		Source        string `json:"source"`
		Published     int64  `json:"published"`
		FailedFetches int64  `json:"failed_fetches"`
		Error         string `json:"error"`
	}
	if err := json.Unmarshal(row.Sources, &sources); err != nil {
		return nil, err
	}
	for _, source := range sources {
		job.Sources = append(job.Sources, &pb.ScrapeSource{
			Source: source.Source, Published: source.Published, FailedFetches: source.FailedFetches, Error: source.Error,
		})
	}
	return job, nil
}
