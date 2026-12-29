package store

import (
	"context"
	"errors"
	"strings"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
)

const (
	noRecordLabelID   = "157afde4-4bf5-4039-8ad2-5a15acc85176"
	noRecordLabelName = "[no label]"
)

type RecordLabelChoice struct {
	ID   uuid.UUID
	Name string
}

func realRecordLabels(labels []*metadatav1.Label) []*metadatav1.Label {
	var kept []*metadatav1.Label
	seen := map[string]bool{}
	for _, label := range labels {
		id, name := strings.ToLower(label.GetId()), label.GetName()
		if id == "" || name == "" || id == noRecordLabelID || strings.EqualFold(name, noRecordLabelName) || seen[id] {
			continue
		}
		seen[id] = true
		kept = append(kept, label)
	}
	return kept
}

func SaveRecordLabels(ctx context.Context, q *db.Queries, releaseID uuid.UUID, labels []*metadatav1.Label) error {
	var ids []uuid.UUID
	for _, label := range realRecordLabels(labels) {
		musicBrainzID, err := uuid.Parse(label.GetId())
		if err != nil {
			return err
		}
		id, err := q.UpsertRecordLabel(ctx, db.UpsertRecordLabelParams{ID: uuid.Must(uuid.NewV7()), MusicbrainzID: &musicBrainzID, Name: label.GetName()})
		if err != nil {
			return err
		}
		ids = append(ids, id)
	}
	return putRecordLabels(ctx, q, releaseID, ids, false)
}

func EditRecordLabels(ctx context.Context, q *db.Queries, releaseID uuid.UUID, choices []RecordLabelChoice) error {
	var ids []uuid.UUID
	for _, choice := range choices {
		id := choice.ID
		if choice.Name != "" {
			var err error
			if id, err = recordLabelNamed(ctx, q, choice.Name); err != nil {
				return err
			}
		} else {
			exists, err := q.RecordLabelExists(ctx, id)
			if err := api.MustExist(exists, err, "record label"); err != nil {
				return err
			}
		}
		ids = append(ids, id)
	}
	return putRecordLabels(ctx, q, releaseID, ids, true)
}

func recordLabelNamed(ctx context.Context, q *db.Queries, name string) (uuid.UUID, error) {
	id, err := q.RecordLabelNamed(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return q.AddRecordLabel(ctx, db.AddRecordLabelParams{ID: uuid.Must(uuid.NewV7()), Name: name})
	}
	return id, err
}

func putRecordLabels(ctx context.Context, q *db.Queries, releaseID uuid.UUID, ids []uuid.UUID, edited bool) error {
	if err := q.DeleteReleaseRecordLabels(ctx, releaseID); err != nil {
		return err
	}
	for i, id := range ids {
		if err := q.InsertReleaseRecordLabel(ctx, db.InsertReleaseRecordLabelParams{ReleaseID: releaseID, Position: int32(i + 1), RecordLabelID: id}); err != nil {
			return err
		}
	}
	return q.RecordLabelsHandled(ctx, db.RecordLabelsHandledParams{ID: releaseID, Edited: edited})
}

func releaseRecordLabels(ctx context.Context, q *db.Queries, id uuid.UUID) ([]*centralv1.ReleaseRecordLabel, error) {
	rows, err := q.ReleaseRecordLabels(ctx, id)
	var labels []*centralv1.ReleaseRecordLabel
	for _, row := range rows {
		labels = append(labels, &centralv1.ReleaseRecordLabel{Id: row.ID.String(), Name: row.Name})
	}
	return labels, err
}

func catalogRecordLabels(ctx context.Context, q *db.Queries, labels []*metadatav1.Label) ([]*centralv1.ReleaseRecordLabel, error) {
	wanted := []uuid.UUID{}
	labels = realRecordLabels(labels)
	for _, label := range labels {
		if id, err := uuid.Parse(label.GetId()); err == nil {
			wanted = append(wanted, id)
		}
	}
	rows, err := q.RecordLabelIDsByMusicBrainzID(ctx, wanted)
	if err != nil {
		return nil, err
	}
	catalogIDs := map[string]string{}
	for _, row := range rows {
		catalogIDs[idText(row.MusicbrainzID)] = row.ID.String()
	}
	var out []*centralv1.ReleaseRecordLabel
	for _, label := range labels {
		out = append(out, &centralv1.ReleaseRecordLabel{Id: catalogIDs[strings.ToLower(label.GetId())], Name: label.GetName()})
	}
	return out, nil
}

func RecordLabels(ctx context.Context, q *db.Queries, ids []uuid.UUID) ([]*centralv1.RecordLabel, error) {
	rows, err := q.RecordLabelsByID(ctx, ids)
	labels := map[uuid.UUID]*centralv1.RecordLabel{}
	for _, row := range rows {
		labels[row.ID] = &centralv1.RecordLabel{Id: row.ID.String(), Name: row.Name, ReleaseCount: row.ReleaseCount}
	}
	return inOrder(ids, labels), err
}
