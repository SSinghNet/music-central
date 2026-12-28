package social

import (
	"context"
	"encoding/base64"
	"strings"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database/db"
)

type cursor struct {
	at time.Time
	id uuid.UUID
}

var newest = cursor{at: time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC), id: uuid.Max}

func (s *Service) ListFeed(ctx context.Context, req *pb.ListFeedRequest) (*pb.ListFeedResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), "")
	if err != nil {
		return nil, err
	}
	before, err := parseCursor(req.GetPageToken())
	if err != nil {
		return nil, err
	}
	rows, err := s.queries.ListFeed(ctx, db.ListFeedParams{UserID: user.ID, BeforeTime: before.at, BeforeID: before.id, RowLimit: page.Limit + 1})
	if err != nil {
		return nil, err
	}
	resp := &pb.ListFeedResponse{}
	if len(rows) > int(page.Limit) {
		rows = rows[:page.Limit]
		last := rows[len(rows)-1]
		resp.NextPageToken = cursor{last.CreatedAt, last.ID}.String()
	}
	var reviewIDs, listIDs []uuid.UUID
	for _, row := range rows {
		if row.IsReview {
			reviewIDs = append(reviewIDs, row.ID)
		} else {
			listIDs = append(listIDs, row.ID)
		}
	}
	reviews, err := s.view.ReviewsByID(ctx, s.queries, reviewIDs)
	if err != nil {
		return nil, err
	}
	found, err := s.view.Lists(ctx, s.queries, listIDs)
	if err != nil {
		return nil, err
	}
	lists := map[string]*pb.List{}
	for _, list := range found {
		lists[list.GetId()] = list
	}
	for _, row := range rows {
		activity := &pb.Activity{Id: row.ID.String(), HappenedAt: timestamppb.New(row.CreatedAt)}
		if review := reviews[row.ID]; review != nil {
			activity.Subject = &pb.Activity_Review{Review: review}
		} else if list := lists[activity.Id]; list != nil {
			activity.Subject = &pb.Activity_List{List: list}
		} else {
			continue
		}
		resp.Activities = append(resp.Activities, activity)
	}
	return resp, nil
}

func (c cursor) String() string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.at.UTC().Format(time.RFC3339Nano) + " " + c.id.String()))
}

func parseCursor(token string) (cursor, error) {
	if token == "" {
		return newest, nil
	}
	invalid := api.Invalid("page_token", "is not valid")
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return cursor{}, invalid
	}
	rawTime, rawID, _ := strings.Cut(string(raw), " ")
	at, err := time.Parse(time.RFC3339Nano, rawTime)
	if err != nil || at.Year() < 1 {
		return cursor{}, invalid
	}
	id, err := api.ParseID("page_token", rawID)
	if err != nil {
		return cursor{}, invalid
	}
	return cursor{at, id}, nil
}
