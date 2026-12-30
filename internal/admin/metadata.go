package admin

import (
	"context"
	"errors"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/resolve"
	"github.com/SSinghNet/music-central/internal/store"
)

const longestQuery = 200

var errChanged = status.Error(codes.Aborted, "the release was changed at the same time, try again")

func (s *Service) SearchMetadata(ctx context.Context, req *pb.SearchMetadataRequest) (*pb.SearchMetadataResponse, error) {
	query, err := api.Text("q", req.GetQ(), 1, longestQuery)
	if err != nil {
		return nil, err
	}
	limit, err := api.PageLimit(req.GetPageSize())
	if err != nil {
		return nil, err
	}
	types, releaseTypes, err := searchTypes(req.GetType())
	if err != nil {
		return nil, err
	}
	found, err := s.metadata.Search(ctx, &metadatav1.SearchRequest{
		Query: query, Types: types, ReleaseTypes: releaseTypes, PageSize: limit, PageToken: req.GetPageToken(),
	})
	if err != nil {
		return nil, resolve.PublicError(err)
	}
	resp := &pb.SearchMetadataResponse{NextPageToken: found.GetNextPageToken()}
	var matches []*metadatav1.ReleaseMatch
	for _, release := range found.GetReleases() {
		matches = append(matches, &metadatav1.ReleaseMatch{Release: release})
	}
	matches = append(matches, found.GetTracks()...)
	if resp.Releases, err = s.candidates(ctx, matches); err != nil {
		return nil, err
	}
	for _, artist := range found.GetArtists() {
		resp.Artists = append(resp.Artists, &pb.MetadataArtist{MusicbrainzId: artist.GetId(), Name: artist.GetName(), Disambiguation: artist.GetDisambiguation()})
	}
	return resp, nil
}

func searchTypes(wanted pb.MetadataSearchType) ([]metadatav1.EntityType, []metadatav1.ReleaseType, error) {
	releases := []metadatav1.EntityType{metadatav1.EntityType_ENTITY_TYPE_RELEASE}
	switch wanted {
	case pb.MetadataSearchType_METADATA_SEARCH_TYPE_UNSPECIFIED:
		return nil, nil, nil
	case pb.MetadataSearchType_METADATA_SEARCH_TYPE_ALBUM:
		return releases, []metadatav1.ReleaseType{metadatav1.ReleaseType_RELEASE_TYPE_ALBUM}, nil
	case pb.MetadataSearchType_METADATA_SEARCH_TYPE_EP:
		return releases, []metadatav1.ReleaseType{metadatav1.ReleaseType_RELEASE_TYPE_EP}, nil
	case pb.MetadataSearchType_METADATA_SEARCH_TYPE_SINGLE:
		return releases, []metadatav1.ReleaseType{metadatav1.ReleaseType_RELEASE_TYPE_SINGLE}, nil
	case pb.MetadataSearchType_METADATA_SEARCH_TYPE_TRACK:
		return []metadatav1.EntityType{metadatav1.EntityType_ENTITY_TYPE_TRACK}, nil, nil
	case pb.MetadataSearchType_METADATA_SEARCH_TYPE_ARTIST:
		return []metadatav1.EntityType{metadatav1.EntityType_ENTITY_TYPE_ARTIST}, nil, nil
	}
	return nil, nil, api.Invalid("type", "must be one of the search types")
}

func (s *Service) ListReleaseGroupEditions(ctx context.Context, req *pb.ListReleaseGroupEditionsRequest) (*pb.ListReleaseGroupEditionsResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	found, err := s.metadata.ListEditions(ctx, &metadatav1.ListEditionsRequest{ReleaseId: id.String()})
	if err != nil {
		return nil, resolve.PublicError(err)
	}
	resp := &pb.ListReleaseGroupEditionsResponse{}
	for _, edition := range found.GetEditions() {
		resp.Editions = append(resp.Editions, &pb.MetadataEdition{
			Id: edition.GetId(), Title: edition.GetTitle(), Disambiguation: edition.GetDisambiguation(), Date: edition.GetDate(),
			Country: edition.GetCountry(), Status: edition.GetStatus(), Format: edition.GetFormat(), TrackCount: edition.GetTrackCount(),
		})
	}
	return resp, nil
}

func (s *Service) AddRelease(ctx context.Context, req *pb.AddReleaseRequest) (*pb.AddReleaseResponse, error) {
	save, err := s.fetch(ctx, req.GetMusicbrainz())
	if err != nil {
		return nil, err
	}
	var release *pb.Release
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		id, err := saveAndLock(ctx, q, save)
		if err != nil {
			return err
		}
		release, err = s.view.Release(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.AddReleaseResponse{Release: release}, nil
}

func (s *Service) fetch(ctx context.Context, reference *pb.MusicBrainzReference) (resolve.Save, error) {
	checked := &pb.MusicBrainzReference{}
	for _, id := range []struct {
		name string
		raw  string
		to   *string
	}{
		{"release_group_id", reference.GetReleaseGroupId(), &checked.ReleaseGroupId},
		{"edition_id", reference.GetEditionId(), &checked.EditionId},
		{"recording_id", reference.GetRecordingId(), &checked.RecordingId},
	} {
		if id.raw == "" {
			continue
		}
		parsed, err := api.ParseID("musicbrainz."+id.name, id.raw)
		if err != nil {
			return nil, err
		}
		*id.to = parsed.String()
	}
	if checked.EditionId != "" && checked.RecordingId != "" {
		return nil, api.Invalid("musicbrainz.edition_id", "cannot be combined with a recording ID")
	}
	save, err := s.resolver.Fetch(ctx, checked, "")
	if errors.Is(err, resolve.ErrIncomplete) {
		return nil, api.Invalid("musicbrainz", "needs a release group ID or the recording ID of a released track")
	}
	return save, resolve.PublicError(err)
}

func saveRelease(ctx context.Context, q *db.Queries, save resolve.Save) (uuid.UUID, error) {
	id, err := save(ctx, q)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errChanged
	}
	return id, err
}

func saveAndLock(ctx context.Context, q *db.Queries, save resolve.Save) (uuid.UUID, error) {
	id, err := saveRelease(ctx, q, save)
	if err != nil {
		return uuid.Nil, err
	}
	locked, err := q.LockReleases(ctx, []uuid.UUID{id})
	if err == nil && len(locked) == 0 {
		return uuid.Nil, errChanged
	}
	return id, err
}

func (s *Service) candidates(ctx context.Context, matches []*metadatav1.ReleaseMatch) ([]*pb.MetadataCandidate, error) {
	var allCredits [][]*metadatav1.ArtistCredit
	for _, match := range matches {
		allCredits = append(allCredits, match.GetRelease().GetArtistCredits())
	}
	credits, err := store.CatalogCredits(ctx, s.queries, allCredits...)
	if err != nil {
		return nil, err
	}
	var candidates []*pb.MetadataCandidate
	for _, match := range matches {
		release := match.GetRelease()
		kind := pb.ReleaseType(release.GetPrimaryType())
		if match.GetRecordingId() != "" {
			kind = pb.ReleaseType_RELEASE_TYPE_TRACK
		}
		candidates = append(candidates, &pb.MetadataCandidate{
			Musicbrainz: &pb.MusicBrainzReference{ReleaseGroupId: release.GetId(), EditionId: match.GetEditionId(), RecordingId: match.GetRecordingId()},
			Title:       release.GetTitle(), ArtistCredits: credits(release.GetArtistCredits()), Type: kind, ReleaseDate: release.GetFirstReleaseDate(),
			CoverUrl: release.GetCoverArtUrl(), Confidence: match.GetConfidence(), EditionNote: match.GetEditionNote(),
		})
	}
	return candidates, nil
}
