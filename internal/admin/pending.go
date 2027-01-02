package admin

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/resolve"
	"github.com/SSinghNet/music-central/internal/store"
)

const (
	topicReleases          = "releases"
	topicLegacyAlbums      = "legacy-albums"
	kindMissingCover       = "missing_cover"
	kindReviewWithoutScore = "review_without_score"
	kindPrefix             = "PENDING_KIND_"
	statusPrefix           = "PENDING_STATUS_"
	matchTimeout           = 20 * time.Second
	longestSource          = 200
	mostDismissed          = 100
)

func (s *Service) ListPendingItems(ctx context.Context, req *pb.ListPendingItemsRequest) (*pb.ListPendingItemsResponse, error) {
	if err := checkSources(req.GetSources()); err != nil {
		return nil, err
	}
	query, err := api.Text("q", req.GetQ(), 0, longestQuery)
	if err != nil {
		return nil, err
	}
	filter := db.AdminListPendingItemsParams{Sources: append([]string{}, req.GetSources()...)}
	if filter.Kinds, err = enumNames("kinds", kindPrefix, pb.PendingKind_name, req.GetKinds()); err != nil {
		return nil, err
	}
	if filter.Statuses, err = enumNames("statuses", statusPrefix, pb.PendingStatus_name, req.GetStatuses()); err != nil {
		return nil, err
	}
	if filter.CreatedFrom, err = api.DateText("created_from", req.GetCreatedFrom()); err != nil {
		return nil, err
	}
	if filter.CreatedTo, err = api.DateText("created_to", req.GetCreatedTo()); err != nil {
		return nil, err
	}
	if filter.Patterns, err = store.SearchPatterns(ctx, s.queries, query); err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.AdminListPendingItemsRow, error) {
		filter.RowLimit, filter.RowOffset = limit, offset
		return s.queries.AdminListPendingItems(ctx, filter)
	}, func(row db.AdminListPendingItemsRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	var rows []db.PendingItem
	for _, row := range found.Rows {
		rows = append(rows, row.PendingItem)
	}
	items, err := s.pendingWithReleases(ctx, s.queries, rows...)
	if err != nil {
		return nil, err
	}
	return &pb.ListPendingItemsResponse{Items: items, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) pendingWithReleases(ctx context.Context, q *db.Queries, rows ...db.PendingItem) ([]*pb.PendingItem, error) {
	var releaseIDs []uuid.UUID
	for _, row := range rows {
		if row.ReleaseID != nil {
			releaseIDs = append(releaseIDs, *row.ReleaseID)
		}
	}
	releases, err := s.view.SummariesByID(ctx, q, releaseIDs)
	if err != nil {
		return nil, err
	}
	var items []*pb.PendingItem
	for _, row := range rows {
		item := pendingMessage(row)
		if row.ReleaseID != nil {
			item.Release = releases[*row.ReleaseID]
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) GetPendingItem(ctx context.Context, req *pb.GetPendingItemRequest) (*pb.GetPendingItemResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	row, err := s.queries.AdminGetPendingItem(ctx, id)
	if err != nil {
		return nil, api.OrNotFound(err, "pending item")
	}
	attempts, err := s.queries.AdminPendingAttempts(ctx, id)
	if err != nil {
		return nil, err
	}
	items, err := s.pendingWithReleases(ctx, s.queries, row)
	if err != nil {
		return nil, err
	}
	resp := &pb.GetPendingItemResponse{Item: items[0]}
	for _, attempt := range attempts {
		resp.Attempts = append(resp.Attempts, &pb.RetryAttempt{AttemptedAt: timestamppb.New(attempt.AttemptedAt), Error: attempt.Error})
	}
	if req.GetWithoutCandidates() {
		return resp, nil
	}
	matches, err := s.lookUpCandidates(ctx, row)
	if err == nil {
		resp.Candidates, err = s.candidates(ctx, matches)
	}
	if err != nil {
		log.Printf("candidates for pending item %s: %v", id, err)
		resp.CandidatesUnavailable = true
	}
	return resp, nil
}

func (s *Service) ListPendingItemCandidates(ctx context.Context, req *pb.ListPendingItemCandidatesRequest) (*pb.ListPendingItemCandidatesResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	row, err := s.queries.AdminGetPendingItem(ctx, id)
	if err != nil {
		return nil, api.OrNotFound(err, "pending item")
	}
	matches, err := s.lookUpCandidates(ctx, row)
	if err != nil {
		return nil, resolve.PublicError(err)
	}
	candidates, err := s.candidates(ctx, matches)
	if err != nil {
		return nil, err
	}
	return &pb.ListPendingItemCandidatesResponse{Candidates: candidates}, nil
}

func (s *Service) GetPendingFilters(ctx context.Context, _ *pb.GetPendingFiltersRequest) (*pb.GetPendingFiltersResponse, error) {
	sources, err := s.queries.AdminPendingSources(ctx)
	if err != nil {
		return nil, err
	}
	return &pb.GetPendingFiltersResponse{Sources: sources}, nil
}

func (s *Service) lookUpCandidates(ctx context.Context, row db.PendingItem) ([]*metadatav1.ReleaseMatch, error) {
	original := pendingMessage(row).GetOriginal()
	if checkOpen(row) != nil || row.ReleaseID != nil || original.GetTitle() == "" || len(original.GetArtists()) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, matchTimeout)
	defer cancel()
	kind := metadatav1.ReleaseKind_RELEASE_KIND_ALBUM
	if original.GetType() == pb.ReleaseType_RELEASE_TYPE_TRACK {
		kind = metadatav1.ReleaseKind_RELEASE_KIND_TRACK
	}
	found, err := s.metadata.MatchRelease(ctx, &metadatav1.MatchReleaseRequest{
		Title: original.GetTitle(), Artists: original.GetArtists(), Kind: kind, ReferenceDate: original.GetReferenceDate(),
	})
	return found.GetCandidates(), err
}

func (s *Service) ResolvePendingItem(ctx context.Context, req *pb.ResolvePendingItemRequest) (*pb.ResolvePendingItemResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	if req.Score != nil && (*req.Score < 0 || *req.Score > 100) {
		return nil, api.Invalid("score", "must be from 0 to 100")
	}
	item, err := s.queries.AdminGetPendingItem(ctx, id)
	if err != nil {
		return nil, api.OrNotFound(err, "pending item")
	}
	if err := checkResolvable(item, req); err != nil {
		return nil, err
	}
	var save resolve.Save
	if req.GetMusicbrainz() != nil {
		if save, err = s.fetch(ctx, req.GetMusicbrainz()); err != nil {
			return nil, err
		}
	}
	var release *pb.Release
	err = s.changeOpenItem(ctx, id, func(q *db.Queries, item db.PendingItem) error {
		if err := checkResolvable(item, req); err != nil {
			return err
		}
		releaseID, err := resolvedRelease(ctx, q, item, save)
		if err != nil {
			return err
		}
		if err := s.completer.Complete(ctx, q, id, releaseID, req.Score); err != nil {
			return err
		}
		if err := q.AdminResolvePendingItem(ctx, db.AdminResolvePendingItemParams{ID: id, ReleaseID: &releaseID}); err != nil {
			return err
		}
		release, err = s.view.Release(ctx, q, releaseID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.ResolvePendingItemResponse{Release: release}, nil
}

func checkResolvable(item db.PendingItem, req *pb.ResolvePendingItemRequest) error {
	if err := checkOpen(item); err != nil {
		return err
	}
	if item.Kind == kindMissingCover {
		return status.Error(codes.FailedPrecondition, "a missing cover is resolved by adding a cover to the release")
	}
	if item.ReleaseID == nil && req.GetMusicbrainz() == nil {
		return api.Invalid("musicbrainz", "is required, because this item is not matched to a release yet")
	}
	if req.Score == nil && needsScore(item) {
		return api.Invalid("score", "is required, because this item has a review without a score")
	}
	if req.Score != nil && item.Topic != topicLegacyAlbums && item.Kind != kindReviewWithoutScore {
		return api.Invalid("score", "is only for albums from the old site")
	}
	return nil
}

func needsScore(item db.PendingItem) bool {
	original := pendingMessage(item).GetOriginal()
	return item.Kind == kindReviewWithoutScore || (original.GetReviewMarkdown() != "" && original.Score == nil)
}

func resolvedRelease(ctx context.Context, q *db.Queries, item db.PendingItem, save resolve.Save) (uuid.UUID, error) {
	if save == nil {
		return *item.ReleaseID, nil
	}
	id, err := saveAndLock(ctx, q, save)
	if err == nil && item.ReleaseID != nil && *item.ReleaseID != id {
		return uuid.Nil, status.Error(codes.FailedPrecondition, "this item already belongs to another release, rematch that release instead")
	}
	return id, err
}

func (s *Service) RetryPendingItem(ctx context.Context, req *pb.RetryPendingItemRequest) (*pb.RetryPendingItemResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	var item *pb.PendingItem
	err = s.changeOpenItem(ctx, id, func(q *db.Queries, _ db.PendingItem) error {
		if err := q.AdminRetryPendingItem(ctx, id); err != nil {
			return err
		}
		var err error
		item, err = s.pendingItem(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.RetryPendingItemResponse{Item: item}, nil
}

func (s *Service) RetryPendingItems(ctx context.Context, req *pb.RetryPendingItemsRequest) (*pb.RetryPendingItemsResponse, error) {
	if err := checkSources(req.GetSources()); err != nil {
		return nil, err
	}
	retried, err := s.queries.AdminRetryPendingItems(ctx, append([]string{}, req.GetSources()...))
	if err != nil {
		return nil, err
	}
	return &pb.RetryPendingItemsResponse{RetriedCount: int32(retried)}, nil
}

func checkSources(sources []string) error {
	for _, source := range sources {
		if _, err := api.Text("sources", source, 0, longestSource); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) DismissPendingItem(ctx context.Context, req *pb.DismissPendingItemRequest) (*pb.DismissPendingItemResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.changeOpenItem(ctx, id, func(q *db.Queries, _ db.PendingItem) error { return q.AdminDismissPendingItem(ctx, id) }); err != nil {
		return nil, err
	}
	return &pb.DismissPendingItemResponse{}, nil
}

func (s *Service) DismissPendingItems(ctx context.Context, req *pb.DismissPendingItemsRequest) (*pb.DismissPendingItemsResponse, error) {
	if len(req.GetIds()) == 0 || len(req.GetIds()) > mostDismissed {
		return nil, api.Invalid("ids", "must have from 1 to %d values", mostDismissed)
	}
	var ids []uuid.UUID
	for _, raw := range req.GetIds() {
		id, err := api.ParseID("ids", raw)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	dismissed, err := s.queries.AdminDismissPendingItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	return &pb.DismissPendingItemsResponse{DismissedCount: int32(dismissed)}, nil
}

func (s *Service) RestorePendingItem(ctx context.Context, req *pb.RestorePendingItemRequest) (*pb.RestorePendingItemResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	var item *pb.PendingItem
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		found, err := q.AdminGetPendingItem(ctx, id)
		if err != nil {
			return api.OrNotFound(err, "pending item")
		}
		if err := checkDismissed(found.Status); err != nil {
			return err
		}
		if found.ReleaseID != nil {
			if _, err := q.LockRelease(ctx, *found.ReleaseID); err != nil {
				return api.OrNotFound(err, "pending item")
			}
		}
		row, err := q.AdminLockPendingItem(ctx, id)
		if err != nil {
			return api.OrNotFound(err, "pending item")
		}
		if err := checkDismissed(row.Status); err != nil {
			return err
		}
		if row.Kind == kindMissingCover {
			if covered, err := q.HasCover(ctx, *row.ReleaseID); err != nil {
				return err
			} else if covered {
				return status.Error(codes.FailedPrecondition, "the release has a cover now, so nothing is missing")
			}
		}
		if err := q.AdminRestorePendingItem(ctx, id); err != nil {
			return err
		}
		item, err = s.pendingItem(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.RestorePendingItemResponse{Item: item}, nil
}

func checkDismissed(itemStatus string) error {
	if itemStatus != "dismissed" {
		return status.Errorf(codes.FailedPrecondition, "pending item is %s, not dismissed", itemStatus)
	}
	return nil
}

func (s *Service) pendingItem(ctx context.Context, q *db.Queries, id uuid.UUID) (*pb.PendingItem, error) {
	row, err := q.AdminGetPendingItem(ctx, id)
	if err != nil {
		return nil, err
	}
	items, err := s.pendingWithReleases(ctx, q, row)
	if err != nil {
		return nil, err
	}
	return items[0], nil
}

func (s *Service) changeOpenItem(ctx context.Context, id uuid.UUID, change func(*db.Queries, db.PendingItem) error) error {
	return database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		item, err := q.AdminLockPendingItem(ctx, id)
		if err != nil {
			return api.OrNotFound(err, "pending item")
		}
		if err := checkOpen(item); err != nil {
			return err
		}
		return change(q, item)
	})
}

func checkOpen(item db.PendingItem) error {
	if item.Status == "resolved" || item.Status == "dismissed" {
		return status.Errorf(codes.FailedPrecondition, "pending item is already %s", item.Status)
	}
	return nil
}

func pendingMessage(row db.PendingItem) *pb.PendingItem {
	item := &pb.PendingItem{
		Id: row.ID.String(), Kind: pb.PendingKind(pb.PendingKind_value[kindPrefix+strings.ToUpper(row.Kind)]),
		Status: pb.PendingStatus(pb.PendingStatus_value[statusPrefix+strings.ToUpper(row.Status)]), RetryCount: row.RetryCount, CreatedAt: timestamppb.New(row.CreatedAt),
	}
	if row.ReleaseID != nil {
		item.ReleaseId = row.ReleaseID.String()
	}
	if row.NextRetryAt != nil {
		item.NextRetryAt = timestamppb.New(*row.NextRetryAt)
	}
	var payload map[string]json.RawMessage
	json.Unmarshal(row.Payload, &payload)
	switch row.Topic {
	case topicReleases:
		item.Source, item.Link = readField[string](payload, "source"), readField[string](payload, "link")
		item.Original = &pb.OriginalItem{
			Title: readField[string](payload, "name"), Artists: readField[[]string](payload, "artists"),
			ReferenceDate: dateOf(readField[time.Time](payload, "publish_date").UTC()),
		}
		switch readField[string](payload, "release_type") {
		case "album":
			item.Original.Type = pb.ReleaseType_RELEASE_TYPE_ALBUM
		case "track":
			item.Original.Type = pb.ReleaseType_RELEASE_TYPE_TRACK
		}
	case topicLegacyAlbums:
		released, _ := time.Parse(time.DateOnly, readField[string](payload, "release_date"))
		item.Original = &pb.OriginalItem{
			Title: readField[string](payload, "name"), Artists: readField[[]string](payload, "artists"), Type: pb.ReleaseType_RELEASE_TYPE_ALBUM,
			ReferenceDate: dateOf(released), Score: readField[*int32](payload, "score"),
			ReviewMarkdown: readField[string](payload, "review"), Tags: readField[[]string](payload, "tags"),
		}
	}
	return item
}

func readField[T any](payload map[string]json.RawMessage, name string) T {
	var value, zero T
	if json.Unmarshal(payload[name], &value) != nil {
		return zero
	}
	return value
}

func dateOf(t time.Time) *date.Date {
	if t.IsZero() {
		return nil
	}
	return &date.Date{Year: int32(t.Year()), Month: int32(t.Month()), Day: int32(t.Day())}
}

func enumNames[E interface {
	~int32
	String() string
}](field, prefix string, known map[int32]string, values []E) ([]string, error) {
	names := []string{}
	for _, value := range values {
		if _, ok := known[int32(value)]; !ok || value == 0 {
			return nil, api.Invalid(field, "has an unknown value")
		}
		names = append(names, strings.ToLower(strings.TrimPrefix(value.String(), prefix)))
	}
	return names, nil
}
