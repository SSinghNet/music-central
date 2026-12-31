package social

import (
	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

type Service struct {
	pb.UnimplementedSocialServiceServer
	pool     *database.Pool
	queries  *db.Queries
	view     store.View
	counting api.Slots
}

func NewService(pool *database.Pool, view store.View) *Service {
	return &Service{pool: pool, queries: db.New(pool), view: view, counting: api.NewSlots(concurrentStatistics)}
}
