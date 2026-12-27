package ingest

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/db"
)

type Completer struct {
	LegacyReviewer string
}

func (c Completer) Complete(ctx context.Context, q *db.Queries, pendingItemID, releaseID uuid.UUID, score *int32) error {
	return errors.New("completing pending items is not built yet")
}
