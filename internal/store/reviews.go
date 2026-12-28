package store

import (
	"context"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/database/db"
)

func (v View) Reviews(ctx context.Context, q *db.Queries, rows []db.Review) ([]*centralv1.Review, error) {
	var userIDs, releaseIDs []uuid.UUID
	for _, row := range rows {
		userIDs, releaseIDs = append(userIDs, row.UserID), append(releaseIDs, row.ReleaseID)
	}
	users, err := v.Users(ctx, q, userIDs)
	if err != nil {
		return nil, err
	}
	releases, err := v.SummariesByID(ctx, q, releaseIDs)
	if err != nil {
		return nil, err
	}
	var reviews []*centralv1.Review
	for _, row := range rows {
		reviews = append(reviews, &centralv1.Review{
			Id: row.ID.String(), User: users[row.UserID], Release: releases[row.ReleaseID], Score: row.Score, TextMarkdown: row.TextMarkdown,
			CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
		})
	}
	return reviews, nil
}

func (v View) ReviewsByID(ctx context.Context, q *db.Queries, ids []uuid.UUID) (map[uuid.UUID]*centralv1.Review, error) {
	byID := map[uuid.UUID]*centralv1.Review{}
	if len(ids) == 0 {
		return byID, nil
	}
	rows, err := q.ReviewsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	reviews, err := v.Reviews(ctx, q, rows)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		byID[row.ID] = reviews[i]
	}
	return byID, nil
}
