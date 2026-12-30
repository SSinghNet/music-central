package queue

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
)

type Name string

const (
	ArtistDetails  Name = "artist_details"
	ReleaseLabels  Name = "release_labels"
	LabelDetails   Name = "label_details"
	Covers         Name = "covers"
	SmallCovers    Name = "small_covers"
	ArtistPhotos   Name = "artist_photos"
	ReleaseDetails Name = "release_details"
)

func Fail(ctx context.Context, q *db.Queries, name Name, id uuid.UUID, cause error) error {
	failure := db.PutQueueFailureParams{Queue: string(name), Error: api.Printable(cause.Error())}
	switch name {
	case ArtistDetails, ArtistPhotos:
		failure.ArtistID = &id
	case ReleaseLabels, ReleaseDetails:
		failure.ReleaseID = &id
	case LabelDetails:
		failure.RecordLabelID = &id
	case SmallCovers:
		failure.CoverID = &id
	default:
		return fmt.Errorf("the queue %q does not keep failures", name)
	}
	return q.PutQueueFailure(ctx, failure)
}

func Clear(ctx context.Context, q *db.Queries, name Name, id uuid.UUID) error {
	return q.ClearQueueFailure(ctx, db.ClearQueueFailureParams{Queue: string(name), ItemID: id})
}

func Retry(ctx context.Context, q *db.Queries, name Name, ids []uuid.UUID, everything bool) (int64, error) {
	ids = append([]uuid.UUID{}, ids...)
	if name == Covers {
		return q.RetryMissingCovers(ctx, db.RetryMissingCoversParams{Everything: everything, Ids: ids})
	}
	requeue, found := map[Name]func(context.Context, []uuid.UUID) error{
		ArtistDetails: q.RequeueArtistDetails, ArtistPhotos: q.RequeueArtistPhotos, ReleaseLabels: q.RequeueReleaseLabels,
		LabelDetails: q.RequeueLabelDetails, SmallCovers: q.RequeueSmallCovers, ReleaseDetails: q.RequeueReleaseDetails,
	}[name]
	if !found {
		return 0, fmt.Errorf("there is no queue %q", name)
	}
	failed, err := q.QueueFailureIDs(ctx, db.QueueFailureIDsParams{Queue: string(name), Everything: everything, Ids: ids})
	if err != nil || len(failed) == 0 {
		return 0, err
	}
	if err := requeue(ctx, failed); err != nil {
		return 0, err
	}
	return q.ClearQueueFailures(ctx, db.ClearQueueFailuresParams{Queue: string(name), ItemIds: failed})
}
