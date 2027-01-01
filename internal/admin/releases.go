package admin

import (
	"context"
	"fmt"
	"strings"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/store"
)

const (
	longestTitle       = 500
	longestLabel       = 100
	longestURL         = 2000
	longestDescription = 50_000
	mostValues         = 200
	trackType          = "track"
)

func (s *Service) UpdateRelease(ctx context.Context, req *pb.UpdateReleaseRequest) (*pb.UpdateReleaseResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	change, err := releaseChange(id, req)
	if err != nil {
		return nil, err
	}
	credits, err := creditRows(req.GetArtistCredits())
	if err != nil {
		return nil, err
	}
	links, err := checkLinks(req.GetLinks().GetValues())
	if err != nil {
		return nil, err
	}
	media, err := checkMedia(req.GetMedia())
	if err != nil {
		return nil, err
	}
	labels, err := checkRecordLabels(req.GetRecordLabels().GetValues())
	if err != nil {
		return nil, err
	}
	err = s.changeRelease(ctx, id, func(q *db.Queries, release db.LockReleasesRow) error {
		if change.Type != nil && (*change.Type == trackType) != (release.Type == trackType) {
			return api.Invalid("type", "cannot change between a track and other types")
		}
		if err := q.UpdateReleaseFields(ctx, change); err != nil {
			return err
		}
		if req.Description != nil {
			if err := store.FieldsNoLongerMissing(ctx, q, id, []string{"description"}); err != nil {
				return err
			}
		}
		if req.ArtistCredits != nil {
			if err := store.ReplaceCredits(ctx, q, id, credits); err != nil {
				return err
			}
		}
		if req.Links != nil {
			if err := store.ReplaceLinks(ctx, q, id, links); err != nil {
				return err
			}
		}
		if req.RecordLabels != nil {
			if err := store.EditRecordLabels(ctx, q, id, labels); err != nil {
				return err
			}
		}
		return editMedia(ctx, q, id, media)
	})
	if api.IsForeignKeyViolation(err) {
		return nil, api.NotFound("artist")
	}
	if err != nil {
		return nil, err
	}
	release, err := s.view.Release(ctx, s.queries, id)
	if err != nil {
		return nil, err
	}
	return &pb.UpdateReleaseResponse{Release: release}, nil
}

func releaseChange(id uuid.UUID, req *pb.UpdateReleaseRequest) (change db.UpdateReleaseFieldsParams, err error) {
	change.ID = id
	for _, text := range []struct {
		field    string
		value    *string
		shortest int
		to       **string
	}{
		{"title", req.Title, 1, &change.Title},
		{"disambiguation", req.Disambiguation, 0, &change.Disambiguation},
		{"edition_note", req.EditionNote, 0, &change.EditionNote},
	} {
		if text.value == nil {
			continue
		}
		value, err := api.Text(text.field, *text.value, text.shortest, longestTitle)
		if err != nil {
			return change, err
		}
		*text.to = &value
	}
	if req.Type != nil {
		names, err := store.ReleaseTypeNames("type", []pb.ReleaseType{*req.Type})
		if err != nil {
			return change, err
		}
		change.Type = &names[0]
	}
	if req.SecondaryTypes != nil {
		if change.SecondaryTypes, err = checkSecondaryTypes(req.SecondaryTypes.GetValues()); err != nil {
			return change, err
		}
	}
	if change.SetReleaseDate, change.ReleaseDate, err = dateChange("release_date", req.ReleaseDate); err != nil {
		return change, err
	}
	if change.SetFirstReleaseDate, change.FirstReleaseDate, err = dateChange("first_release_date", req.FirstReleaseDate); err != nil {
		return change, err
	}
	change.SetDuration = req.Duration != nil
	if change.DurationMs, err = milliseconds("duration", req.Duration); err != nil {
		return change, err
	}
	if req.Description != nil {
		change.DescriptionText, change.DescriptionSourceUrl, change.DescriptionLicense, err = checkSourcedText("description", req.Description)
	}
	return change, err
}

func dateChange(field string, value *date.Date) (bool, *string, error) {
	text, err := api.DateText(field, value)
	return value != nil, text, err
}

func checkSecondaryTypes(values []string) ([]string, error) {
	if len(values) > mostValues {
		return nil, api.Invalid("secondary_types", "must have at most %d values", mostValues)
	}
	checked := []string{}
	for i, value := range values {
		value, err := api.Text(fmt.Sprintf("secondary_types.values[%d]", i), value, 1, longestLabel)
		if err != nil {
			return nil, err
		}
		checked = append(checked, value)
	}
	return checked, nil
}

func checkSourcedText(field string, value *pb.SourcedText) (text, sourceURL, license *string, err error) {
	values := [3]string{}
	if values[0], err = api.Text(field+".text", value.GetText(), 0, longestDescription); err != nil {
		return nil, nil, nil, err
	}
	if values[0] != "" {
		if value.GetSourceUrl() != "" {
			if values[1], err = checkURL(field+".source_url", value.GetSourceUrl()); err != nil {
				return nil, nil, nil, err
			}
		}
		if values[2], err = api.Text(field+".license", value.GetLicense(), 0, longestLabel); err != nil {
			return nil, nil, nil, err
		}
	}
	return &values[0], &values[1], &values[2], nil
}

func creditRows(edit *pb.ArtistCreditsEdit) ([]db.InsertReleaseCreditParams, error) {
	if edit == nil {
		return nil, nil
	}
	if len(edit.GetValues()) == 0 || len(edit.GetValues()) > mostValues {
		return nil, api.Invalid("artist_credits", "must have from 1 to %d artists", mostValues)
	}
	var rows []db.InsertReleaseCreditParams
	for i, credit := range edit.GetValues() {
		field := fmt.Sprintf("artist_credits.values[%d].", i)
		artistID, err := api.ParseID(field+"artist_id", credit.GetArtistId())
		if err != nil {
			return nil, err
		}
		name, err := api.Text(field+"name", credit.GetName(), 1, longestTitle)
		if err != nil {
			return nil, err
		}
		if _, err := api.Text(field+"join_phrase", credit.GetJoinPhrase(), 0, longestLabel); err != nil {
			return nil, err
		}
		rows = append(rows, db.InsertReleaseCreditParams{ArtistID: artistID, Name: name, JoinPhrase: credit.GetJoinPhrase()})
	}
	return rows, nil
}

func checkLinks(links []*pb.Link) ([]*pb.Link, error) {
	if len(links) > mostValues {
		return nil, api.Invalid("links", "must have at most %d values", mostValues)
	}
	var checked []*pb.Link
	for i, link := range links {
		field := fmt.Sprintf("links.values[%d].", i)
		kind, err := api.Text(field+"type", link.GetType(), 1, longestLabel)
		if err != nil {
			return nil, err
		}
		address, err := checkURL(field+"url", link.GetUrl())
		if err != nil {
			return nil, err
		}
		checked = append(checked, &pb.Link{Type: kind, Url: address})
	}
	return checked, nil
}

func checkRecordLabels(labels []*pb.ReleaseRecordLabel) ([]store.RecordLabelChoice, error) {
	if len(labels) > mostValues {
		return nil, api.Invalid("record_labels", "must have at most %d values", mostValues)
	}
	var checked []store.RecordLabelChoice
	for i, label := range labels {
		field := fmt.Sprintf("record_labels.values[%d].", i)
		if label.GetId() != "" {
			id, err := api.ParseID(field+"id", label.GetId())
			if err != nil {
				return nil, err
			}
			checked = append(checked, store.RecordLabelChoice{ID: id})
			continue
		}
		name, err := api.Text(field+"name", label.GetName(), 1, longestTitle)
		if err != nil {
			return nil, err
		}
		checked = append(checked, store.RecordLabelChoice{Name: name})
	}
	return checked, nil
}

func checkURL(field, raw string) (string, error) {
	address, err := api.Text(field, raw, 1, longestURL)
	if err != nil {
		return "", err
	}
	if !api.IsWebURL(address) {
		return "", api.Invalid(field, "must be an http or https URL")
	}
	return address, nil
}

func (s *Service) DeleteRelease(ctx context.Context, req *pb.DeleteReleaseRequest) (*pb.DeleteReleaseResponse, error) {
	id, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	return &pb.DeleteReleaseResponse{}, s.changeRelease(ctx, id, func(q *db.Queries, _ db.LockReleasesRow) error {
		if err := checkUnused(ctx, q, id); err != nil {
			return err
		}
		if err := q.DismissResolvedMentions(ctx, &id); err != nil {
			return err
		}
		if err := q.DismissMentions(ctx, id); err != nil {
			return err
		}
		if err := q.PutEveryReleaseCoverUnused(ctx, id); err != nil {
			return err
		}
		return q.DeleteRelease(ctx, id)
	})
}

func checkUnused(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	uses, err := q.ReleaseUses(ctx, id)
	if err != nil {
		return err
	}
	var held []string
	for _, use := range []struct {
		what  string
		count int32
	}{
		{"reviews", uses.Reviews}, {"listened marks", uses.Listened}, {"list entries", uses.ListItems}, {"to-listen entries", uses.ToListen}, {"open pending items", uses.PendingItems},
	} {
		if use.count > 0 {
			held = append(held, fmt.Sprintf("%s: %d", use.what, use.count))
		}
	}
	if len(held) > 0 {
		return status.Errorf(codes.FailedPrecondition, "the release was not deleted, because it is still used (%s)", strings.Join(held, ", "))
	}
	return nil
}

func (s *Service) RematchRelease(ctx context.Context, req *pb.RematchReleaseRequest) (*pb.RematchReleaseResponse, error) {
	from, err := api.ParseID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	exists, err := s.queries.ReleaseExists(ctx, from)
	if err := api.MustExist(exists, err, "release"); err != nil {
		return nil, err
	}
	save, err := s.fetch(ctx, req.GetMusicbrainz())
	if err != nil {
		return nil, err
	}
	var release *pb.Release
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		to, err := saveRelease(ctx, q, save)
		if err != nil {
			return err
		}
		if to == from {
			return api.Invalid("musicbrainz", "is what this release is already matched to")
		}
		if err := moveRelease(ctx, q, from, to); err != nil {
			return err
		}
		release, err = s.view.Release(ctx, q, to)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.RematchReleaseResponse{Release: release}, nil
}

func moveRelease(ctx context.Context, q *db.Queries, from, to uuid.UUID) error {
	if err := q.LockListsWithRelease(ctx, from); err != nil {
		return err
	}
	locked, err := q.LockReleases(ctx, []uuid.UUID{from, to})
	if err != nil {
		return err
	}
	if len(locked) != 2 {
		return errChanged
	}
	conflicts, err := q.RematchConflicts(ctx, db.RematchConflictsParams{FromReleaseID: from, ToReleaseID: to})
	if err != nil {
		return err
	}
	var problems []string
	if conflicts.Reviewers > 0 {
		problems = append(problems, fmt.Sprintf("users who reviewed both releases: %d", conflicts.Reviewers))
	}
	if conflicts.Lists > 0 {
		problems = append(problems, fmt.Sprintf("lists that contain both releases: %d", conflicts.Lists))
	}
	if len(problems) > 0 {
		return status.Errorf(codes.FailedPrecondition, "nothing was moved, because one of each pair would be lost (%s); remove the extra ones first", strings.Join(problems, ", "))
	}
	for _, move := range []func() error{
		func() error { return q.MoveNewMusic(ctx, db.MoveNewMusicParams{FromReleaseID: from, ToReleaseID: to}) },
		func() error { return q.MoveReviews(ctx, db.MoveReviewsParams{FromReleaseID: from, ToReleaseID: to}) },
		func() error {
			return q.MoveListItems(ctx, db.MoveListItemsParams{FromReleaseID: from, ToReleaseID: to})
		},
		func() error {
			return q.MoveLegacyAlbums(ctx, db.MoveLegacyAlbumsParams{FromReleaseID: &from, ToReleaseID: &to})
		},
		func() error {
			return q.MovePendingItems(ctx, db.MovePendingItemsParams{FromReleaseID: &from, ToReleaseID: &to})
		},
		func() error {
			return q.CopyManualReleaseTags(ctx, db.CopyManualReleaseTagsParams{FromReleaseID: from, ToReleaseID: to})
		},
		func() error { return q.DeleteManualReleaseTags(ctx, from) },
		func() error { return q.CopyListened(ctx, db.CopyListenedParams{FromReleaseID: from, ToReleaseID: to}) },
		func() error { return q.DeleteReleaseListened(ctx, from) },
		func() error { return q.CopyToListen(ctx, db.CopyToListenParams{FromReleaseID: from, ToReleaseID: to}) },
		func() error { return q.DeleteReleaseToListen(ctx, from) },
		func() error { return q.DeleteHeardToListen(ctx, to) },
		func() error { return q.PutReleaseCoversUnused(ctx, from) },
		func() error { return q.DeleteReleaseWithoutAdminCovers(ctx, from) },
	} {
		if err := move(); err != nil {
			return err
		}
	}
	return nil
}
