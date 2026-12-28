package admin

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
)

type trackEdit struct {
	position    int32
	title       *string
	setDuration bool
	duration    *int64
}

type mediumEdit struct {
	position int32
	tracks   []trackEdit
}

func checkMedia(edit *pb.MediaEdit) ([]mediumEdit, error) {
	var media []mediumEdit
	seen := map[int32]bool{}
	for i, medium := range edit.GetValues() {
		field := fmt.Sprintf("media.values[%d].", i)
		if seen[medium.GetPosition()] {
			return nil, api.Invalid(field+"position", "is listed twice")
		}
		seen[medium.GetPosition()] = true
		checked := mediumEdit{position: medium.GetPosition()}
		for j, track := range medium.GetTracks() {
			field := fmt.Sprintf("%stracks[%d].", field, j)
			change := trackEdit{position: track.GetPosition(), setDuration: track.Duration != nil}
			if track.Title != nil {
				title, err := api.Text(field+"title", *track.Title, 1, longestTitle)
				if err != nil {
					return nil, err
				}
				change.title = &title
			}
			var err error
			if change.duration, err = milliseconds(field+"duration", track.Duration); err != nil {
				return nil, err
			}
			checked.tracks = append(checked.tracks, change)
		}
		media = append(media, checked)
	}
	return media, nil
}

func milliseconds(field string, value *durationpb.Duration) (*int64, error) {
	if value == nil || value.AsDuration() == 0 {
		return nil, nil
	}
	if value.CheckValid() != nil || value.AsDuration() < time.Millisecond {
		return nil, api.Invalid(field, "must be at least a millisecond, or 0 to clear it")
	}
	length := value.AsDuration().Milliseconds()
	return &length, nil
}

func editMedia(ctx context.Context, q *db.Queries, releaseID uuid.UUID, edits []mediumEdit) error {
	if len(edits) == 0 {
		return nil
	}
	tracks, err := q.ReleaseTracks(ctx, releaseID)
	if err != nil {
		return err
	}
	credits, err := q.ReleaseTrackCredits(ctx, releaseID)
	if err != nil {
		return err
	}
	for i, edit := range edits {
		var stored []db.ReleaseTracksRow
		for _, track := range tracks {
			if track.MediumPosition == edit.position {
				stored = append(stored, track)
			}
		}
		if err := checkEveryTrackIsListed(fmt.Sprintf("media.values[%d]", i), stored, edit.tracks); err != nil {
			return err
		}
		if err := q.DeleteMediumTracks(ctx, db.DeleteMediumTracksParams{ReleaseID: releaseID, MediumPosition: edit.position}); err != nil {
			return err
		}
		for place, change := range edit.tracks {
			track := stored[slices.IndexFunc(stored, func(track db.ReleaseTracksRow) bool { return track.Position == change.position })]
			row := db.InsertTrackParams{
				ReleaseID: releaseID, MediumPosition: edit.position, Position: stored[place].Position, Number: stored[place].Number,
				Title: *cmp.Or(change.title, &track.Title), DurationMs: track.DurationMs, RecordingID: track.RecordingID,
			}
			if change.setDuration {
				row.DurationMs = change.duration
			}
			if err := q.InsertTrack(ctx, row); err != nil {
				return err
			}
			position := int32(0)
			for _, credit := range credits {
				if credit.MediumPosition != edit.position || credit.TrackPosition != change.position {
					continue
				}
				position++
				if err := q.InsertTrackCredit(ctx, db.InsertTrackCreditParams{
					ReleaseID: releaseID, MediumPosition: edit.position, TrackPosition: row.Position, Position: position,
					ArtistID: credit.ArtistID, Name: credit.Name, JoinPhrase: credit.JoinPhrase,
				}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func checkEveryTrackIsListed(field string, stored []db.ReleaseTracksRow, edits []trackEdit) error {
	if len(stored) == 0 {
		return api.Invalid(field+".position", "is not a medium of this release that has tracks")
	}
	var want, got []int32
	for _, track := range stored {
		want = append(want, track.Position)
	}
	for _, edit := range edits {
		got = append(got, edit.position)
	}
	slices.Sort(got)
	if !slices.Equal(want, got) {
		return api.Invalid(field+".tracks", "must list every track of the medium once, by its present position")
	}
	return nil
}
