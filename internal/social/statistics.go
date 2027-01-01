package social

import (
	"context"
	"slices"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

const (
	mostRanked           = 10
	concurrentStatistics = 2
	scoreRanges          = 10
)

func (s *Service) GetUserStatistics(ctx context.Context, req *pb.GetUserStatisticsRequest) (*pb.GetUserStatisticsResponse, error) {
	id, err := api.ParseID("user_id", req.GetUserId())
	if err != nil {
		return nil, err
	}
	if req.GetYear() < 0 || req.GetYear() > 9999 {
		return nil, api.Invalid("year", "must be from 1 to 9999, or 0 for all time")
	}
	period := db.ReviewTotalsParams{UserID: id, FromTime: startOf(1), ToTime: startOf(10_000)}
	if req.GetYear() != 0 {
		period.FromTime, period.ToTime = startOf(int(req.GetYear())), startOf(int(req.GetYear())+1)
	}
	release, err := s.counting.Take(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	resp := &pb.GetUserStatisticsResponse{}
	err = database.InSnapshot(ctx, s.pool, func(q *db.Queries) error {
		exists, err := q.UserExists(ctx, id)
		if err := api.MustExist(exists, err, "user"); err != nil {
			return err
		}
		if resp.Years, err = q.ReviewYears(ctx, id); err != nil {
			return err
		}
		totals, err := q.ReviewTotals(ctx, period)
		if err != nil {
			return err
		}
		resp.ReviewCount, resp.ArtistCount = totals.ReviewCount, totals.ArtistCount
		if totals.ReviewCount > 0 {
			resp.AverageScore = &totals.AverageScore
		}
		for _, fill := range []func(context.Context, *db.Queries, db.ReviewTotalsParams, *pb.GetUserStatisticsResponse) error{
			s.fillPeriods(req.GetYear() != 0), s.fillTags, s.fillRecordLabels, s.fillArtists, s.fillExtremes,
		} {
			if err := fill(ctx, q, period, resp); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func startOf(year int) time.Time { return time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC) }

func (s *Service) fillPeriods(withMonths bool) func(context.Context, *db.Queries, db.ReviewTotalsParams, *pb.GetUserStatisticsResponse) error {
	return func(ctx context.Context, q *db.Queries, period db.ReviewTotalsParams, resp *pb.GetUserStatisticsResponse) error {
		for i := range int32(scoreRanges) {
			resp.Scores = append(resp.Scores, &pb.ScoreCount{LowestScore: i * 10, HighestScore: i*10 + 9})
		}
		resp.Scores[scoreRanges-1].HighestScore = 100
		scores, err := q.ReviewScoreRanges(ctx, db.ReviewScoreRangesParams(period))
		if err != nil {
			return err
		}
		for _, row := range scores {
			resp.Scores[row.ScoreRange].ReviewCount = row.ReviewCount
		}
		decades, err := q.ReviewedDecades(ctx, db.ReviewedDecadesParams(period))
		if err != nil {
			return err
		}
		for _, row := range decades {
			resp.ReleaseDecades = append(resp.ReleaseDecades, &pb.PeriodCount{Period: row.Decade, ReviewCount: row.ReviewCount, AverageScore: row.AverageScore})
		}
		if !withMonths {
			return nil
		}
		for month := range int32(12) {
			resp.ReviewMonths = append(resp.ReviewMonths, &pb.PeriodCount{Period: month + 1})
		}
		months, err := q.ReviewMonths(ctx, db.ReviewMonthsParams(period))
		if err != nil {
			return err
		}
		for _, row := range months {
			resp.ReviewMonths[row.Month-1] = &pb.PeriodCount{Period: row.Month, ReviewCount: row.ReviewCount, AverageScore: row.AverageScore}
		}
		return nil
	}
}

func (s *Service) fillTags(ctx context.Context, q *db.Queries, period db.ReviewTotalsParams, resp *pb.GetUserStatisticsResponse) error {
	rows, err := q.ReviewedTags(ctx, db.ReviewedTagsParams{UserID: period.UserID, FromTime: period.FromTime, ToTime: period.ToTime, RowLimit: mostRanked})
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	tags, err := store.Tags(ctx, q, ids)
	if err != nil {
		return err
	}
	for i, tag := range tags {
		resp.Tags = append(resp.Tags, &pb.TagStatistics{Tag: tag, ReviewCount: rows[i].ReviewCount, AverageScore: rows[i].AverageScore})
	}
	return nil
}

func (s *Service) fillRecordLabels(ctx context.Context, q *db.Queries, period db.ReviewTotalsParams, resp *pb.GetUserStatisticsResponse) error {
	rows, err := q.ReviewedRecordLabels(ctx, db.ReviewedRecordLabelsParams{UserID: period.UserID, FromTime: period.FromTime, ToTime: period.ToTime, RowLimit: mostRanked})
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	labels, err := store.RecordLabels(ctx, q, ids)
	if err != nil {
		return err
	}
	for i, label := range labels {
		resp.RecordLabels = append(resp.RecordLabels, &pb.RecordLabelStatistics{RecordLabel: label, ReviewCount: rows[i].ReviewCount, AverageScore: rows[i].AverageScore})
	}
	return nil
}

func (s *Service) fillArtists(ctx context.Context, q *db.Queries, period db.ReviewTotalsParams, resp *pb.GetUserStatisticsResponse) error {
	rows, err := q.ReviewedArtists(ctx, db.ReviewedArtistsParams{UserID: period.UserID, FromTime: period.FromTime, ToTime: period.ToTime, RowLimit: mostRanked})
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	artists, err := s.view.Artists(ctx, q, ids)
	if err != nil {
		return err
	}
	for i, artist := range artists {
		resp.Artists = append(resp.Artists, &pb.ArtistStatistics{Artist: artist, ReviewCount: rows[i].ReviewCount, AverageScore: rows[i].AverageScore})
	}
	return nil
}

func (s *Service) fillExtremes(ctx context.Context, q *db.Queries, period db.ReviewTotalsParams, resp *pb.GetUserStatisticsResponse) error {
	rows, err := q.ExtremeReviews(ctx, db.ExtremeReviewsParams{UserID: period.UserID, FromTime: period.FromTime, ToTime: period.ToTime, Most: mostRanked})
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	reviews, err := s.view.ReviewExcerptsByID(ctx, q, ids)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.IsHigh {
			resp.HighestReviews = append(resp.HighestReviews, reviews[row.ID])
		} else {
			resp.LowestReviews = append(resp.LowestReviews, reviews[row.ID])
		}
	}
	slices.Reverse(resp.LowestReviews)
	return nil
}
