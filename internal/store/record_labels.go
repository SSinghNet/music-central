package store

import (
	"context"
	"errors"
	"slices"
	"strings"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/queue"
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
			var err error
			if id, err = q.HoldRecordLabel(ctx, id); err != nil {
				return api.OrNotFound(err, "record label")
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
	if err != nil {
		return uuid.Nil, err
	}
	return q.HoldRecordLabel(ctx, id)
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
	if err := q.RecordLabelsHandled(ctx, db.RecordLabelsHandledParams{ID: releaseID, Edited: edited}); err != nil {
		return err
	}
	return queue.Clear(ctx, q, queue.ReleaseLabels, releaseID)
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
	rows, err := q.RecordLabelsByMusicBrainzID(ctx, wanted)
	if err != nil {
		return nil, err
	}
	known := map[string]db.RecordLabelsByMusicBrainzIDRow{}
	for _, row := range rows {
		known[idText(row.MusicbrainzID)] = row
	}
	var out []*centralv1.ReleaseRecordLabel
	for _, label := range labels {
		shown := &centralv1.ReleaseRecordLabel{Name: label.GetName()}
		if row, found := known[strings.ToLower(label.GetId())]; found {
			shown.Id = row.ID.String()
			if row.NameKept {
				shown.Name = row.Name
			}
		}
		out = appendLabelOnce(out, shown)
	}
	return out, nil
}

func appendLabelOnce(labels []*centralv1.ReleaseRecordLabel, label *centralv1.ReleaseRecordLabel) []*centralv1.ReleaseRecordLabel {
	if label.GetId() != "" && slices.ContainsFunc(labels, func(known *centralv1.ReleaseRecordLabel) bool { return known.GetId() == label.GetId() }) {
		return labels
	}
	return append(labels, label)
}

func RecordLabels(ctx context.Context, q *db.Queries, ids []uuid.UUID) ([]*centralv1.RecordLabel, error) {
	rows, err := q.RecordLabelsByID(ctx, ids)
	labels := map[uuid.UUID]*centralv1.RecordLabel{}
	for _, row := range rows {
		labels[row.ID] = &centralv1.RecordLabel{Id: row.ID.String(), Name: row.Name, ReleaseCount: row.ReleaseCount}
	}
	return inOrder(ids, labels), err
}

func MergeRecordLabels(ctx context.Context, q *db.Queries, from, to uuid.UUID) error {
	locked, err := q.LockRecordLabels(ctx, []uuid.UUID{from, to})
	if err := api.MustExist(len(locked) == 2, err, "record label"); err != nil {
		return err
	}
	source, target := locked[0], locked[1]
	if source.ID != from {
		source, target = target, source
	}
	if err := q.MoveRecordLabelReleases(ctx, db.MoveRecordLabelReleasesParams{FromID: from, ToID: to}); err != nil {
		return err
	}
	if err := q.DeleteRecordLabelReleases(ctx, from); err != nil {
		return err
	}
	if err := q.PointRecordLabelsTo(ctx, db.PointRecordLabelsToParams{FromID: from, ToID: &to}); err != nil {
		return err
	}
	if err := queue.Clear(ctx, q, queue.LabelDetails, from); err != nil {
		return err
	}
	if source.MusicbrainzID == nil || target.MusicbrainzID != nil {
		return nil
	}
	if err := q.ForgetRecordLabelMusicBrainzID(ctx, from); err != nil {
		return err
	}
	return q.GiveRecordLabelMusicBrainzID(ctx, db.GiveRecordLabelMusicBrainzIDParams{ID: to, MusicbrainzID: source.MusicbrainzID, MusicbrainzName: source.MusicbrainzName})
}

func SaveRecordLabelDetails(ctx context.Context, q *db.Queries, id, musicBrainzID uuid.UUID, label *metadatav1.LabelDetails) error {
	begin, beginErr := api.DateText("begin_date", label.GetBeginDate())
	end, endErr := api.DateText("end_date", label.GetEndDate())
	if err := errors.Join(beginErr, endErr); err != nil {
		return err
	}
	saved, err := q.SetRecordLabelDetails(ctx, db.SetRecordLabelDetailsParams{
		ID: id, MusicbrainzID: &musicBrainzID, Country: label.GetCountry(), BeginDate: begin, EndDate: end, Ended: label.GetEnded(),
		DescriptionText: label.GetDescription().GetText(), DescriptionSourceUrl: api.WebURLOrNone(label.GetDescription().GetSourceUrl()), DescriptionLicense: label.GetDescription().GetLicense(),
		Complete: !slices.Contains(label.GetUnavailableSources(), metadatav1.Source_SOURCE_WIKIPEDIA),
	})
	if err != nil || saved == 0 {
		return err
	}
	if err := queue.Clear(ctx, q, queue.LabelDetails, id); err != nil {
		return err
	}
	if err := q.DeleteRecordLabelLinks(ctx, id); err != nil {
		return err
	}
	for i, link := range WebLinks(label.GetLinks()) {
		if err := q.InsertRecordLabelLink(ctx, db.InsertRecordLabelLinkParams{RecordLabelID: id, Position: int32(i + 1), Type: link.GetType(), Url: link.GetUrl()}); err != nil {
			return err
		}
	}
	if err := q.DeleteRecordLabelParents(ctx, id); err != nil {
		return err
	}
	for i, parent := range label.GetParents() {
		parentID, err := uuid.Parse(parent.GetId())
		if err != nil {
			return err
		}
		if err := q.InsertRecordLabelParent(ctx, db.InsertRecordLabelParentParams{RecordLabelID: id, Position: int32(i + 1), MusicbrainzID: parentID, Name: parent.GetName()}); err != nil {
			return err
		}
	}
	return nil
}

func RecordLabelDetails(ctx context.Context, q *db.Queries, id uuid.UUID) (*centralv1.RecordLabelDetails, error) {
	row, err := q.RecordLabelDetails(ctx, id)
	if err != nil {
		return nil, api.OrNotFound(err, "record label")
	}
	details := &centralv1.RecordLabelDetails{
		MusicbrainzId: idText(row.MusicbrainzID), Country: row.Country, BeginDate: api.Date(row.BeginDate), EndDate: api.Date(row.EndDate), Ended: row.Ended,
		Description: SourcedText(row.DescriptionText, row.DescriptionSourceUrl, row.DescriptionLicense),
	}
	links, err := q.RecordLabelLinks(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, link := range links {
		details.Links = append(details.Links, &centralv1.Link{Type: link.Type, Url: link.Url})
	}
	parents, err := q.RecordLabelParents(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, parent := range parents {
		details.Parents = appendLabelOnce(details.Parents, &centralv1.ReleaseRecordLabel{Id: idText(parent.CatalogID), Name: parent.Name})
	}
	return details, nil
}

func RecordLabel(ctx context.Context, q *db.Queries, id uuid.UUID) (*centralv1.RecordLabel, error) {
	labels, err := RecordLabels(ctx, q, []uuid.UUID{id})
	if err := api.MustExist(len(labels) == 1, err, "record label"); err != nil {
		return nil, err
	}
	return labels[0], nil
}
