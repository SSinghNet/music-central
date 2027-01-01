package admin

import (
	"context"
	"slices"
	"strings"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/resolve"
	"github.com/SSinghNet/music-central/internal/store"
)

func (s *Service) GetMetadataDiff(ctx context.Context, req *pb.GetMetadataDiffRequest) (*pb.GetMetadataDiffResponse, error) {
	id, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	stored, err := s.view.Release(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	metadata, err := s.currentMetadata(ctx, stored.GetMusicbrainz())
	if err != nil {
		return nil, err
	}
	current, err := metadata.Release(ctx, s.queries)
	if err != nil {
		return nil, err
	}
	storedValues, err := fieldValues(stored)
	if err != nil {
		return nil, err
	}
	currentValues, err := fieldValues(current)
	if err != nil {
		return nil, err
	}
	genres, err := metadata.Genres(ctx, s.queries)
	if err != nil {
		return nil, err
	}
	storedValues["tags"], currentValues["tags"] = tagValues(stored.GetTags(), genres)
	resp := &pb.GetMetadataDiffResponse{}
	for _, field := range metadata.Fields {
		before, after := valueOrNull(storedValues[field]), valueOrNull(currentValues[field])
		if !proto.Equal(before, after) {
			resp.Differences = append(resp.Differences, &pb.FieldDifference{Field: field, Stored: before, Current: after})
		}
	}
	return resp, nil
}

func (s *Service) ApplyMetadataDiff(ctx context.Context, req *pb.ApplyMetadataDiffRequest) (*pb.ApplyMetadataDiffResponse, error) {
	id, err := api.ParseID("release_id", req.GetReleaseId())
	if err != nil {
		return nil, err
	}
	release, err := s.view.Release(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	known := store.MetadataFields(release.GetMusicbrainz().GetRecordingId() != "")
	for _, field := range req.GetFields() {
		if !slices.Contains(known, field) {
			return nil, api.Invalid("fields", "has %q, but this release only has %s", field, strings.Join(known, ", "))
		}
	}
	metadata, err := s.currentMetadata(ctx, release.GetMusicbrainz())
	if err != nil {
		return nil, err
	}
	fields := req.GetFields()
	if len(fields) == 0 {
		fields = metadata.Fields
	}
	for _, field := range fields {
		if slices.Contains(metadata.Unavailable, field) {
			return nil, status.Errorf(codes.Unavailable, "the source of %s is not available, try again later", field)
		}
	}
	err = s.changeRelease(ctx, id, func(q *db.Queries, _ db.LockReleasesRow) error { return metadata.Apply(ctx, q, id, fields) })
	if err != nil {
		return nil, err
	}
	if release, err = s.view.Release(ctx, s.queries, id); err != nil {
		return nil, err
	}
	return &pb.ApplyMetadataDiffResponse{Release: release}, nil
}

func (s *Service) currentMetadata(ctx context.Context, reference *pb.MusicBrainzReference) (*store.Metadata, error) {
	if reference.GetRecordingId() != "" {
		track, err := s.metadata.GetTrack(ctx, &metadatav1.GetTrackRequest{Id: reference.GetRecordingId()})
		if err != nil {
			return nil, resolve.PublicError(err)
		}
		return store.TrackMetadata(track.GetRecording())
	}
	album, err := s.metadata.GetRelease(ctx, &metadatav1.GetReleaseRequest{Id: reference.GetReleaseGroupId(), EditionId: reference.GetEditionId()})
	if err != nil {
		return nil, resolve.PublicError(err)
	}
	return store.AlbumMetadata(album.GetRelease(), reference.GetEditionId())
}

func (s *Service) changeRelease(ctx context.Context, id uuid.UUID, change func(*db.Queries, db.LockReleasesRow) error) error {
	return database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		locked, err := q.LockReleases(ctx, []uuid.UUID{id})
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return api.NotFound("release")
		}
		return change(q, locked[0])
	})
}

func fieldValues(release *pb.Release) (map[string]*structpb.Value, error) {
	encoded, err := protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true}.Marshal(release)
	if err != nil {
		return nil, err
	}
	object := &structpb.Struct{}
	if err := protojson.Unmarshal(encoded, object); err != nil {
		return nil, err
	}
	values := object.GetFields()
	for name, value := range values["stats"].GetStructValue().GetFields() {
		values[name] = value
	}
	return values, nil
}

func tagValues(stored []*pb.ReleaseTag, genres []string) (before, after *structpb.Value) {
	var storedNames, currentNames []string
	manual, spelling := map[string]bool{}, map[string]string{}
	for _, tag := range stored {
		key := strings.ToLower(tag.GetName())
		if tag.GetSource() == pb.TagSource_TAG_SOURCE_MANUAL {
			manual[key] = true
			continue
		}
		spelling[key] = tag.GetName()
		storedNames = append(storedNames, tag.GetName())
	}
	for _, name := range genres {
		key := strings.ToLower(name)
		if manual[key] {
			continue
		}
		if known, ok := spelling[key]; ok {
			name = known
		}
		if !slices.Contains(currentNames, name) {
			currentNames = append(currentNames, name)
		}
	}
	return sortedList(storedNames), sortedList(currentNames)
}

func sortedList(names []string) *structpb.Value {
	slices.Sort(names)
	list := &structpb.ListValue{}
	for _, name := range names {
		list.Values = append(list.Values, structpb.NewStringValue(name))
	}
	return structpb.NewListValue(list)
}

func valueOrNull(value *structpb.Value) *structpb.Value {
	if value == nil {
		return structpb.NewNullValue()
	}
	return value
}
