package catalog

import (
	"context"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

const (
	maxQueryLength    = 200
	searchesAtOnce    = 4
	longestSearchWait = 5 * time.Second
)

type Service struct {
	pb.UnimplementedCatalogServiceServer
	queries   *db.Queries
	view      store.View
	searching api.Slots
}

func NewService(queries *db.Queries, view store.View) *Service {
	return &Service{queries: queries, view: view, searching: api.NewSlots(searchesAtOnce)}
}

var sorts = map[pb.ReleaseSort]string{
	pb.ReleaseSort_RELEASE_SORT_UNSPECIFIED:    "newest",
	pb.ReleaseSort_RELEASE_SORT_NEWEST:         "newest",
	pb.ReleaseSort_RELEASE_SORT_OLDEST:         "oldest",
	pb.ReleaseSort_RELEASE_SORT_TITLE:          "title",
	pb.ReleaseSort_RELEASE_SORT_HIGHEST_SCORE:  "highest_score",
	pb.ReleaseSort_RELEASE_SORT_RECENTLY_ADDED: "recently_added",
}

func (s *Service) list(ctx context.Context, filter db.ListReleaseIDsParams, types []pb.ReleaseType, sort pb.ReleaseSort, page api.Page) ([]*pb.ReleaseSummary, api.Listing[uuid.UUID], error) {
	var found api.Listing[uuid.UUID]
	var err error
	if filter.Types, err = store.ReleaseTypeNames("types", types); err != nil {
		return nil, found, err
	}
	var known bool
	if filter.Sort, known = sorts[sort]; !known {
		return nil, found, api.Invalid("sort", "is unknown")
	}
	found, err = api.ListIDs(page, func(limit, offset int32) ([]db.ListReleaseIDsRow, error) {
		filter.RowLimit, filter.RowOffset = limit, offset
		return s.queries.ListReleaseIDs(ctx, filter)
	})
	if err != nil {
		return nil, found, err
	}
	releases, err := s.view.Summaries(ctx, s.queries, found.Rows)
	return releases, found, err
}

func (s *Service) ListReleases(ctx context.Context, req *pb.ListReleasesRequest) (*pb.ListReleasesResponse, error) {
	var (
		filter db.ListReleaseIDsParams
		err    error
	)
	if filter.ArtistID, err = optionalID("artist_id", req.GetArtistId()); err != nil {
		return nil, err
	}
	if filter.TagID, err = optionalID("tag_id", req.GetTagId()); err != nil {
		return nil, err
	}
	if filter.RecordLabelID, err = optionalID("record_label_id", req.GetRecordLabelId()); err != nil {
		return nil, err
	}
	if filter.MusicbrainzID, err = optionalID("musicbrainz_id", req.GetMusicbrainzId()); err != nil {
		return nil, err
	}
	if filter.ReleasedFrom, err = api.DateText("released_from", req.GetReleasedFrom()); err != nil {
		return nil, err
	}
	if filter.ReleasedTo, err = api.DateText("released_to", req.GetReleasedTo()); err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	releases, found, err := s.list(ctx, filter, req.GetTypes(), req.GetSort(), page)
	if err != nil {
		return nil, err
	}
	return &pb.ListReleasesResponse{Releases: releases, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) ListArtistReleases(ctx context.Context, req *pb.ListArtistReleasesRequest) (*pb.ListArtistReleasesResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	exists, err := s.queries.ArtistExists(ctx, id)
	if err := api.MustExist(exists, err, "artist"); err != nil {
		return nil, err
	}
	releases, found, err := s.list(ctx, db.ListReleaseIDsParams{ArtistID: &id}, req.GetTypes(), req.GetSort(), page)
	if err != nil {
		return nil, err
	}
	return &pb.ListArtistReleasesResponse{Releases: releases, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) ListTagReleases(ctx context.Context, req *pb.ListTagReleasesRequest) (*pb.ListTagReleasesResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	exists, err := s.queries.TagExists(ctx, id)
	if err := api.MustExist(exists, err, "tag"); err != nil {
		return nil, err
	}
	releases, found, err := s.list(ctx, db.ListReleaseIDsParams{TagID: &id}, req.GetTypes(), req.GetSort(), page)
	if err != nil {
		return nil, err
	}
	return &pb.ListTagReleasesResponse{Releases: releases, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) GetRelease(ctx context.Context, req *pb.GetReleaseRequest) (*pb.GetReleaseResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	release, err := s.view.Release(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	return &pb.GetReleaseResponse{Release: release}, nil
}

func (s *Service) ListArtists(ctx context.Context, req *pb.ListArtistsRequest) (*pb.ListArtistsResponse, error) {
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	found, err := api.ListIDs(page, func(limit, offset int32) ([]db.ListArtistIDsRow, error) {
		return s.queries.ListArtistIDs(ctx, db.ListArtistIDsParams{RowLimit: limit, RowOffset: offset})
	})
	if err != nil {
		return nil, err
	}
	artists, err := s.view.Artists(ctx, s.queries, found.Rows)
	if err != nil {
		return nil, err
	}
	return &pb.ListArtistsResponse{Artists: artists, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) GetArtist(ctx context.Context, req *pb.GetArtistRequest) (*pb.GetArtistResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	artist, err := s.view.Artist(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	return &pb.GetArtistResponse{Artist: artist}, nil
}

func (s *Service) ListTags(ctx context.Context, req *pb.ListTagsRequest) (*pb.ListTagsResponse, error) {
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	if _, known := pb.TagSort_name[int32(req.GetSort())]; !known {
		return nil, api.Invalid("sort", "is unknown")
	}
	mostReleases := req.GetSort() == pb.TagSort_TAG_SORT_MOST_RELEASES
	found, err := api.ListIDs(page, func(limit, offset int32) ([]db.ListTagIDsRow, error) {
		return s.queries.ListTagIDs(ctx, db.ListTagIDsParams{MostReleases: mostReleases, RowLimit: limit, RowOffset: offset})
	})
	if err != nil {
		return nil, err
	}
	tags, err := store.Tags(ctx, s.queries, found.Rows)
	if err != nil {
		return nil, err
	}
	return &pb.ListTagsResponse{Tags: tags, NextPageToken: found.Next, TotalSize: found.Total}, nil
}

func (s *Service) GetTag(ctx context.Context, req *pb.GetTagRequest) (*pb.GetTagResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	tags, err := store.Tags(ctx, s.queries, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	if len(tags) == 0 {
		return nil, api.NotFound("tag")
	}
	return &pb.GetTagResponse{Tag: tags[0]}, nil
}

func (s *Service) Search(ctx context.Context, req *pb.SearchRequest) (*pb.SearchResponse, error) {
	query, err := api.Text("q", req.GetQ(), 1, maxQueryLength)
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	wanted := map[pb.SearchType]bool{}
	for _, t := range req.GetTypes() {
		if _, known := pb.SearchType_name[int32(t)]; !known || t == pb.SearchType_SEARCH_TYPE_UNSPECIFIED {
			return nil, api.Invalid("types", "has an unknown search type")
		}
		wanted[t] = true
	}
	release, err := s.startSearch(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	patterns, err := store.SearchPatterns(ctx, s.queries, query)
	if err != nil {
		return nil, err
	}

	params := func(limit, offset int32) db.SearchReleaseIDsParams {
		return db.SearchReleaseIDsParams{Patterns: patterns, Query: query, RowLimit: limit, RowOffset: offset}
	}
	resp := &pb.SearchResponse{}
	find := func(kind pb.SearchType, search func() (api.Listing[uuid.UUID], error)) ([]uuid.UUID, int32) {
		if err != nil || (len(wanted) > 0 && !wanted[kind]) {
			return nil, 0
		}
		var found api.Listing[uuid.UUID]
		found, err = search()
		if found.Next != "" {
			resp.NextPageToken = found.Next
		}
		return found.Rows, found.Total
	}
	var releases, artists, tags, lists, labels []uuid.UUID
	releases, resp.TotalReleases = find(pb.SearchType_SEARCH_TYPE_RELEASE, func() (api.Listing[uuid.UUID], error) {
		return api.ListIDs(page, func(limit, offset int32) ([]db.SearchReleaseIDsRow, error) {
			return s.queries.SearchReleaseIDs(ctx, params(limit, offset))
		})
	})
	artists, resp.TotalArtists = find(pb.SearchType_SEARCH_TYPE_ARTIST, func() (api.Listing[uuid.UUID], error) {
		return api.ListIDs(page, func(limit, offset int32) ([]db.SearchArtistIDsRow, error) {
			return s.queries.SearchArtistIDs(ctx, db.SearchArtistIDsParams(params(limit, offset)))
		})
	})
	tags, resp.TotalTags = find(pb.SearchType_SEARCH_TYPE_TAG, func() (api.Listing[uuid.UUID], error) {
		return api.ListIDs(page, func(limit, offset int32) ([]db.SearchTagIDsRow, error) {
			return s.queries.SearchTagIDs(ctx, db.SearchTagIDsParams(params(limit, offset)))
		})
	})
	lists, resp.TotalLists = find(pb.SearchType_SEARCH_TYPE_LIST, func() (api.Listing[uuid.UUID], error) {
		return api.ListIDs(page, func(limit, offset int32) ([]db.SearchListIDsRow, error) {
			return s.queries.SearchListIDs(ctx, db.SearchListIDsParams(params(limit, offset)))
		})
	})
	labels, resp.TotalRecordLabels = find(pb.SearchType_SEARCH_TYPE_RECORD_LABEL, func() (api.Listing[uuid.UUID], error) {
		return api.ListIDs(page, func(limit, offset int32) ([]db.SearchRecordLabelIDsRow, error) {
			return s.queries.SearchRecordLabelIDs(ctx, db.SearchRecordLabelIDsParams(params(limit, offset)))
		})
	})
	if err != nil {
		return nil, err
	}
	if resp.Releases, err = s.view.Summaries(ctx, s.queries, releases); err != nil {
		return nil, err
	}
	if resp.Artists, err = s.view.Artists(ctx, s.queries, artists); err != nil {
		return nil, err
	}
	if resp.Tags, err = store.Tags(ctx, s.queries, tags); err != nil {
		return nil, err
	}
	if resp.RecordLabels, err = store.RecordLabels(ctx, s.queries, labels); err != nil {
		return nil, err
	}
	if resp.Lists, err = s.view.Lists(ctx, s.queries, lists); err != nil {
		return nil, err
	}
	return resp, nil
}

func (s *Service) startSearch(ctx context.Context) (release func(), err error) {
	waiting, cancel := context.WithTimeout(ctx, longestSearchWait)
	defer cancel()
	release, err = s.searching.Take(waiting)
	if err != nil && ctx.Err() == nil {
		return nil, status.Error(codes.Unavailable, "too many searches at once, try again in a moment")
	}
	return release, err
}

func (s *Service) ListNewMusic(ctx context.Context, req *pb.ListNewMusicRequest) (*pb.ListNewMusicResponse, error) {
	filter := db.ListNewMusicParams{Sources: append([]string{}, req.GetSources()...), SpecialLabels: append([]string{}, req.GetSpecialLabels()...)}
	var err error
	if filter.Types, err = store.ReleaseTypeNames("types", req.GetTypes()); err != nil {
		return nil, err
	}
	for field, values := range map[string][]string{"sources": filter.Sources, "special_labels": filter.SpecialLabels} {
		for _, value := range values {
			if _, err := api.Text(field, value, 0, maxQueryLength); err != nil {
				return nil, err
			}
		}
	}
	if filter.PublishedFrom, err = api.DateText("published_from", req.GetPublishedFrom()); err != nil {
		return nil, err
	}
	if filter.PublishedTo, err = api.DateText("published_to", req.GetPublishedTo()); err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req)
	if err != nil {
		return nil, err
	}
	found, err := api.List(page, func(limit, offset int32) ([]db.ListNewMusicRow, error) {
		filter.RowLimit, filter.RowOffset = limit, offset
		return s.queries.ListNewMusic(ctx, filter)
	}, func(row db.ListNewMusicRow) int32 { return row.Total })
	if err != nil {
		return nil, err
	}
	var releaseIDs []uuid.UUID
	for _, row := range found.Rows {
		releaseIDs = append(releaseIDs, row.ReleaseID)
	}
	releases, err := s.view.SummariesByID(ctx, s.queries, releaseIDs)
	if err != nil {
		return nil, err
	}
	resp := &pb.ListNewMusicResponse{NextPageToken: found.Next, TotalSize: found.Total}
	for _, row := range found.Rows {
		resp.Items = append(resp.Items, &pb.NewMusicItem{
			Id: row.ID.String(), Release: releases[row.ReleaseID], Source: row.Source, Link: row.Link,
			PublishDate: timestamppb.New(row.PublishDate), SpecialLabel: row.SpecialLabel,
		})
	}
	return resp, nil
}

func (s *Service) GetNewMusicFilters(ctx context.Context, _ *pb.GetNewMusicFiltersRequest) (*pb.GetNewMusicFiltersResponse, error) {
	sources, err := s.queries.NewMusicSources(ctx)
	if err != nil {
		return nil, err
	}
	labels, err := s.queries.NewMusicSpecialLabels(ctx)
	if err != nil {
		return nil, err
	}
	return &pb.GetNewMusicFiltersResponse{Sources: sources, SpecialLabels: labels}, nil
}

func optionalID(field, raw string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	id, err := api.ParseID(field, raw)
	return &id, err
}
