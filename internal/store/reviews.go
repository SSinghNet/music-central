package store

import (
	"context"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/database/db"
)

const longestExcerpt = 1000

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

func (v View) ReviewExcerptsByID(ctx context.Context, q *db.Queries, ids []uuid.UUID) (map[uuid.UUID]*centralv1.Review, error) {
	byID := map[uuid.UUID]*centralv1.Review{}
	if len(ids) == 0 {
		return byID, nil
	}
	rows, err := q.ReviewExcerpts(ctx, db.ReviewExcerptsParams{Ids: ids, Longest: longestExcerpt})
	if err != nil {
		return nil, err
	}
	var cut []db.Review
	for _, row := range rows {
		cut = append(cut, db.Review{
			ID: row.ID, UserID: row.UserID, ReleaseID: row.ReleaseID, Score: row.Score, TextMarkdown: row.TextMarkdown,
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		})
	}
	reviews, err := v.Reviews(ctx, q, cut)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		reviews[i].TextCut = row.TextCut
		byID[row.ID] = reviews[i]
	}
	return byID, nil
}

func (v View) ReviewExcerpts(ctx context.Context, q *db.Queries, ids []uuid.UUID) ([]*centralv1.Review, error) {
	byID, err := v.ReviewExcerptsByID(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	var reviews []*centralv1.Review
	for _, id := range ids {
		if review, exists := byID[id]; exists {
			reviews = append(reviews, review)
		}
	}
	return reviews, nil
}
