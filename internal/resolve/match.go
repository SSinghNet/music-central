package resolve

import (
	"context"
	"errors"
	"fmt"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	ErrNoMatch     = errors.New("no match")
	ErrReleaseGone = errors.New("the release was deleted during the lookup")
	errNoRecording = errors.New("the track match has no recording ID")
)

func Reference(match *metadatav1.ReleaseMatch, kind metadatav1.ReleaseKind) (reference *centralv1.MusicBrainzReference, editionNote string, err error) {
	if match == nil {
		return nil, "", ErrNoMatch
	}
	reference = &centralv1.MusicBrainzReference{ReleaseGroupId: match.GetRelease().GetId()}
	if kind == metadatav1.ReleaseKind_RELEASE_KIND_TRACK {
		if match.GetRecordingId() == "" {
			return nil, "", errNoRecording
		}
		reference.RecordingId = match.GetRecordingId()
	} else if match.GetEditionId() != "" {
		reference.EditionId, editionNote = match.GetEditionId(), match.GetEditionNote()
	}
	return reference, editionNote, nil
}

func (r *Resolver) Match(ctx context.Context, req *metadatav1.MatchReleaseRequest) (Save, error) {
	resp, err := r.metadata.MatchRelease(ctx, req)
	if err != nil {
		return nil, err
	}
	reference, editionNote, err := Reference(resp.GetMatch(), req.GetKind())
	if err != nil {
		return nil, err
	}
	return r.Fetch(ctx, reference, editionNote)
}

func IsOutage(err error) bool {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded:
		return true
	default:
		return false
	}
}

func PublicError(err error) error {
	if err == nil {
		return nil
	}
	if IsOutage(err) || status.Code(err) == codes.ResourceExhausted {
		return status.Error(codes.Unavailable, "music-metadata is not available, try again later")
	}
	switch status.Code(err) {
	case codes.NotFound:
		return status.Error(codes.NotFound, "music-metadata found nothing with that MusicBrainz ID")
	case codes.InvalidArgument:
		return status.Errorf(codes.InvalidArgument, "music-metadata rejected the request: %s", status.Convert(err).Message())
	case codes.Canceled:
		return err
	default:
		return fmt.Errorf("music-metadata: %v", err)
	}
}
