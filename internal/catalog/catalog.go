package catalog

import (
	"context"
	"strings"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

const maxQueryLength = 200

type Service struct {
	pb.UnimplementedCatalogServiceServer
	queries *db.Queries
	view    store.View
}

func NewService(queries *db.Queries, view store.View) *Service {
	return &Service{queries: queries, view: view}
}

var sorts = map[pb.ReleaseSort]string{
	pb.ReleaseSort_RELEASE_SORT_UNSPECIFIED:    "newest",
	pb.ReleaseSort_RELEASE_SORT_NEWEST:         "newest",
	pb.ReleaseSort_RELEASE_SORT_OLDEST:         "oldest",
	pb.ReleaseSort_RELEASE_SORT_TITLE:          "title",
	pb.ReleaseSort_RELEASE_SORT_HIGHEST_SCORE:  "highest_score",
	pb.ReleaseSort_RELEASE_SORT_RECENTLY_ADDED: "recently_added",
}

func (s *Service) list(ctx context.Context, filter db.ListReleaseIDsParams, types []pb.ReleaseType, sort pb.ReleaseSort, page api.Page) ([]*pb.ReleaseSummary, string, error) {
	var err error
	if filter.Types, err = store.ReleaseTypeNames("types", types); err != nil {
		return nil, "", err
	}
	var known bool
	if filter.Sort, known = sorts[sort]; !known {
		return nil, "", api.Invalid("sort", "is unknown")
	}
	filter.RowLimit, filter.RowOffset = page.LimitWithNext(), page.Offset
	ids, err := s.queries.ListReleaseIDs(ctx, filter)
	if err != nil {
		return nil, "", err
	}
	ids, next := api.Cut(ids, page)
	releases, err := s.view.Summaries(ctx, s.queries, ids)
	return releases, next, err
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
	if filter.MusicbrainzID, err = optionalID("musicbrainz_id", req.GetMusicbrainzId()); err != nil {
		return nil, err
	}
	if filter.ReleasedFrom, err = api.DateText("released_from", req.GetReleasedFrom()); err != nil {
		return nil, err
	}
	if filter.ReleasedTo, err = api.DateText("released_to", req.GetReleasedTo()); err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	releases, next, err := s.list(ctx, filter, req.GetTypes(), req.GetSort(), page)
	if err != nil {
		return nil, err
	}
	return &pb.ListReleasesResponse{Releases: releases, NextPageToken: next}, nil
}

func (s *Service) ListArtistReleases(ctx context.Context, req *pb.ListArtistReleasesRequest) (*pb.ListArtistReleasesResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	exists, err := s.queries.ArtistExists(ctx, id)
	if err := api.MustExist(exists, err, "artist"); err != nil {
		return nil, err
	}
	releases, next, err := s.list(ctx, db.ListReleaseIDsParams{ArtistID: &id}, req.GetTypes(), req.GetSort(), page)
	if err != nil {
		return nil, err
	}
	return &pb.ListArtistReleasesResponse{Releases: releases, NextPageToken: next}, nil
}

func (s *Service) ListTagReleases(ctx context.Context, req *pb.ListTagReleasesRequest) (*pb.ListTagReleasesResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	exists, err := s.queries.TagExists(ctx, id)
	if err := api.MustExist(exists, err, "tag"); err != nil {
		return nil, err
	}
	releases, next, err := s.list(ctx, db.ListReleaseIDsParams{TagID: &id}, req.GetTypes(), req.GetSort(), page)
	if err != nil {
		return nil, err
	}
	return &pb.ListTagReleasesResponse{Releases: releases, NextPageToken: next}, nil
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
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	ids, err := s.queries.ListTagIDs(ctx, db.ListTagIDsParams{RowLimit: page.LimitWithNext(), RowOffset: page.Offset})
	if err != nil {
		return nil, err
	}
	ids, next := api.Cut(ids, page)
	tags, err := store.Tags(ctx, s.queries, ids)
	if err != nil {
		return nil, err
	}
	return &pb.ListTagsResponse{Tags: tags, NextPageToken: next}, nil
}

func (s *Service) Search(ctx context.Context, req *pb.SearchRequest) (*pb.SearchResponse, error) {
	query, err := api.Text("q", req.GetQ(), 1, maxQueryLength)
	if err != nil {
		return nil, err
	}
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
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
	patterns, err := s.queries.SearchWords(ctx, strings.Fields(query))
	if err != nil {
		return nil, err
	}
	for i, word := range patterns {
		patterns[i] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(word) + "%"
	}

	params := db.SearchReleaseIDsParams{Patterns: patterns, Query: query, RowLimit: page.LimitWithNext(), RowOffset: page.Offset}
	resp := &pb.SearchResponse{}
	find := func(kind pb.SearchType, search func() ([]uuid.UUID, error)) []uuid.UUID {
		if err != nil || (len(wanted) > 0 && !wanted[kind]) {
			return nil
		}
		var ids []uuid.UUID
		ids, err = search()
		ids, next := api.Cut(ids, page)
		if next != "" {
			resp.NextPageToken = next
		}
		return ids
	}
	releases := find(pb.SearchType_SEARCH_TYPE_RELEASE, func() ([]uuid.UUID, error) { return s.queries.SearchReleaseIDs(ctx, params) })
	artists := find(pb.SearchType_SEARCH_TYPE_ARTIST, func() ([]uuid.UUID, error) {
		return s.queries.SearchArtistIDs(ctx, db.SearchArtistIDsParams(params))
	})
	tags := find(pb.SearchType_SEARCH_TYPE_TAG, func() ([]uuid.UUID, error) { return s.queries.SearchTagIDs(ctx, db.SearchTagIDsParams(params)) })
	lists := find(pb.SearchType_SEARCH_TYPE_LIST, func() ([]uuid.UUID, error) { return s.queries.SearchListIDs(ctx, db.SearchListIDsParams(params)) })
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
	if resp.Lists, err = s.view.Lists(ctx, s.queries, lists); err != nil {
		return nil, err
	}
	return resp, nil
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
	page, err := api.ParsePage(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	filter.RowLimit, filter.RowOffset = page.LimitWithNext(), page.Offset
	rows, err := s.queries.ListNewMusic(ctx, filter)
	if err != nil {
		return nil, err
	}
	rows, next := api.Cut(rows, page)
	var releaseIDs []uuid.UUID
	for _, row := range rows {
		releaseIDs = append(releaseIDs, row.ReleaseID)
	}
	releases, err := s.view.SummariesByID(ctx, s.queries, releaseIDs)
	if err != nil {
		return nil, err
	}
	resp := &pb.ListNewMusicResponse{NextPageToken: next}
	for _, row := range rows {
		resp.Items = append(resp.Items, &pb.NewMusicItem{
			Id: row.ID.String(), Release: releases[row.ReleaseID], Source: row.Source, Link: row.Link,
			PublishDate: timestamppb.New(row.PublishDate), SpecialLabel: row.SpecialLabel,
		})
	}
	return resp, nil
}

func optionalID(field, raw string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	id, err := api.ParseID(field, raw)
	return &id, err
}
