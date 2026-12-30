package ingest

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/queue"
	"github.com/SSinghNet/music-central/internal/store"
)

func isPermanent(err error) bool {
	code := status.Code(err)
	return code == codes.NotFound || code == codes.InvalidArgument || errors.Is(err, store.ErrOtherEdition)
}

func (w *Worker) giveUp(ctx context.Context, name queue.Name, id uuid.UUID, cause error, stop func(*db.Queries) (int64, error)) error {
	if !isPermanent(cause) {
		return cause
	}
	return errors.Join(cause, database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
		stopped, err := stop(q)
		if err != nil || stopped == 0 {
			return err
		}
		return queue.Fail(ctx, q, name, id, cause)
	}))
}
