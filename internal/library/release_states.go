package library

import (
	"cmp"
	"context"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database/db"
)

const mostReleaseStates = 100

func (s *Service) ListMyReleaseStates(ctx context.Context, req *pb.ListMyReleaseStatesRequest) (*pb.ListMyReleaseStatesResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	ids, err := distinctReleaseIDs(req.GetReleaseIds())
	if err != nil {
		return nil, err
	}
	marks, err := s.queries.ListenedAt(ctx, db.ListenedAtParams{UserID: user.ID, ReleaseIds: ids})
	if err != nil {
		return nil, err
	}
	states := map[uuid.UUID]*pb.ReleaseState{}
	for _, mark := range marks {
		states[mark.ReleaseID] = &pb.ReleaseState{ReleaseId: mark.ReleaseID.String(), Marked: mark.MarkedAt != nil}
		if listenedAt := cmp.Or(mark.MarkedAt, mark.ReviewedAt); listenedAt != nil {
			states[mark.ReleaseID].ListenedAt = timestamppb.New(*listenedAt)
		}
		if mark.SavedAt != nil {
			states[mark.ReleaseID].ToListenAt = timestamppb.New(*mark.SavedAt)
		}
	}
	rows, err := s.queries.UserReleaseReviews(ctx, db.UserReleaseReviewsParams{UserID: user.ID, ReleaseIds: ids})
	if err != nil {
		return nil, err
	}
	var reviewIDs []uuid.UUID
	for _, row := range rows {
		reviewIDs = append(reviewIDs, row.ID)
	}
	reviewsByID := s.view.ReviewExcerptsByID
	if len(ids) == 1 {
		reviewsByID = s.view.ReviewsByID
	}
	reviews, err := reviewsByID(ctx, s.queries, reviewIDs)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if state, exists := states[row.ReleaseID]; exists {
			state.Review = reviews[row.ID]
		}
	}
	resp := &pb.ListMyReleaseStatesResponse{}
	for _, id := range ids {
		if state, exists := states[id]; exists {
			resp.States = append(resp.States, state)
		}
	}
	return resp, nil
}

func distinctReleaseIDs(raw []string) ([]uuid.UUID, error) {
	const field = "release_ids"
	if len(raw) == 0 {
		return nil, api.Invalid(field, "is required")
	}
	if len(raw) > mostReleaseStates {
		return nil, api.Invalid(field, "must have at most %d IDs", mostReleaseStates)
	}
	var ids []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, text := range raw {
		id, err := api.ParseID(field, text)
		if err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}
