package social

import (
	"context"
	"encoding/csv"
	"slices"
	"strconv"
	"strings"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	mostExportBytes = 128 << 20
	reviewsAtOnce   = 200
	listenedAtOnce  = 5000
	listsAtOnce     = 100
)

var releaseColumns = []string{"title", "artists", "type", "release_date", "musicbrainz_id", "musicbrainz_edition_id"}

type table struct {
	text   strings.Builder
	writer *csv.Writer
}

func newTable(columns ...string) (*table, error) {
	t := &table{}
	t.writer = csv.NewWriter(&t.text)
	return t, t.writer.Write(columns)
}

func (t *table) add(cells ...string) error {
	for i, cell := range cells {
		if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
			cells[i] = "'" + cell
		}
	}
	if err := t.writer.Write(cells); err != nil {
		return err
	}
	if t.text.Len() > mostExportBytes {
		return status.Errorf(codes.FailedPrecondition, "this is too much to export at once, the most is %d MB", mostExportBytes>>20)
	}
	return nil
}

func (s *Service) ExportMyData(ctx context.Context, req *pb.ExportMyDataRequest) (*pb.ExportMyDataResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	var name string
	var write func(context.Context, *db.Queries, uuid.UUID) (*table, error)
	switch req.GetKind() {
	case pb.ExportKind_EXPORT_KIND_REVIEWS:
		name, write = "reviews", exportReviews
	case pb.ExportKind_EXPORT_KIND_LISTENED:
		name, write = "listened", exportListened
	case pb.ExportKind_EXPORT_KIND_LISTS:
		name, write = "lists", exportLists
	default:
		return nil, api.Invalid("kind", "must be reviews, listened or lists")
	}
	var filled *table
	err = database.InSnapshot(ctx, s.pool, func(q *db.Queries) error {
		var err error
		filled, err = write(ctx, q, user.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	filled.writer.Flush()
	if err := filled.writer.Error(); err != nil {
		return nil, err
	}
	return &pb.ExportMyDataResponse{
		FileName: name + "-" + time.Now().UTC().Format(time.DateOnly) + ".csv", ContentType: "text/csv; charset=utf-8", Content: filled.text.String(),
	}, nil
}

func exportReviews(ctx context.Context, q *db.Queries, userID uuid.UUID) (*table, error) {
	t, err := newTable(slices.Concat(releaseColumns, []string{"score", "text", "created_at", "updated_at"})...)
	if err != nil {
		return nil, err
	}
	before := newest
	for {
		rows, err := q.ExportReviews(ctx, db.ExportReviewsParams{UserID: userID, BeforeTime: before.at, BeforeID: before.id, RowLimit: reviewsAtOnce})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			cells := releaseCells(row.Title, row.Artists, row.Type, row.ReleaseDate, row.ReleaseGroupID, row.EditionID, row.RecordingID)
			if err := t.add(append(cells, strconv.Itoa(int(row.Score)), row.TextMarkdown, timeCell(row.CreatedAt), timeCell(row.UpdatedAt))...); err != nil {
				return nil, err
			}
			before = cursor{row.CreatedAt, row.ID}
		}
		if len(rows) < reviewsAtOnce {
			return t, nil
		}
	}
}

func exportListened(ctx context.Context, q *db.Queries, userID uuid.UUID) (*table, error) {
	t, err := newTable(slices.Concat(releaseColumns, []string{"listened_at", "marked", "reviewed"})...)
	if err != nil {
		return nil, err
	}
	before := newest
	for {
		rows, err := q.ExportListened(ctx, db.ExportListenedParams{UserID: userID, BeforeTime: before.at, BeforeID: before.id, RowLimit: listenedAtOnce})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			cells := releaseCells(row.Title, row.Artists, row.Type, row.ReleaseDate, row.ReleaseGroupID, row.EditionID, row.RecordingID)
			if err := t.add(append(cells, timeCell(row.ListenedAt), strconv.FormatBool(row.Marked), strconv.FormatBool(row.Reviewed))...); err != nil {
				return nil, err
			}
			before = cursor{row.ListenedAt, row.ID}
		}
		if len(rows) < listenedAtOnce {
			return t, nil
		}
	}
}

func exportLists(ctx context.Context, q *db.Queries, userID uuid.UUID) (*table, error) {
	t, err := newTable(slices.Concat([]string{"list_id", "list_name", "list_description", "list_created_at", "list_updated_at", "position"}, releaseColumns)...)
	if err != nil {
		return nil, err
	}
	lists, err := q.ExportLists(ctx, userID)
	if err != nil {
		return nil, err
	}
	for some := range slices.Chunk(lists, listsAtOnce) {
		var ids []uuid.UUID
		for _, list := range some {
			ids = append(ids, list.ID)
		}
		rows, err := q.ExportListItems(ctx, ids)
		if err != nil {
			return nil, err
		}
		items := map[uuid.UUID][]db.ExportListItemsRow{}
		for _, row := range rows {
			items[row.ListID] = append(items[row.ListID], row)
		}
		for _, list := range some {
			about := []string{list.ID.String(), list.Name, list.Description, timeCell(list.CreatedAt), timeCell(list.UpdatedAt)}
			if len(items[list.ID]) == 0 {
				if err := t.add(slices.Concat(about, make([]string, 1+len(releaseColumns)))...); err != nil {
					return nil, err
				}
			}
			for _, row := range items[list.ID] {
				cells := releaseCells(row.Title, row.Artists, row.Type, row.ReleaseDate, row.ReleaseGroupID, row.EditionID, row.RecordingID)
				if err := t.add(slices.Concat(about, []string{strconv.Itoa(int(row.Position))}, cells)...); err != nil {
					return nil, err
				}
			}
		}
	}
	return t, nil
}

func releaseCells(title, artists, kind, released string, groupID uuid.UUID, editionID, recordingID *uuid.UUID) []string {
	musicBrainzID, edition := groupID.String(), ""
	if recordingID != nil {
		musicBrainzID = recordingID.String()
	}
	if editionID != nil {
		edition = editionID.String()
	}
	return []string{title, artists, kind, released, musicBrainzID, edition}
}

func timeCell(at time.Time) string { return at.UTC().Format(time.RFC3339) }
