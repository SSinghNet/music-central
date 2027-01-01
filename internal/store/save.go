package store

import (
	"context"
	"errors"
	"fmt"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
)

type Edition struct {
	ID   string
	Note string
}

var ErrOtherEdition = errors.New("the answer has another edition")

func SaveAlbum(ctx context.Context, q *db.Queries, release *metadatav1.Release, requested Edition) (uuid.UUID, error) {
	album, err := albumRow(release, requested)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.Must(uuid.NewV7())
	album.ID = id
	created, err := q.InsertAlbum(ctx, album)
	if err != nil {
		return uuid.Nil, err
	}
	if created == 0 {
		return q.AlbumID(ctx, db.AlbumIDParams{ReleaseGroupID: album.ReleaseGroupID, EditionID: album.EditionID})
	}

	if err := saveCredits(ctx, q, id, release.GetArtistCredits()); err != nil {
		return uuid.Nil, err
	}
	if err := saveLinks(ctx, q, id, release.GetLinks()); err != nil {
		return uuid.Nil, err
	}
	if err := saveGenres(ctx, q, id, release.GetGenres()); err != nil {
		return uuid.Nil, err
	}
	if err := SaveRecordLabels(ctx, q, id, release.GetEdition().GetLabels()); err != nil {
		return uuid.Nil, err
	}
	return id, saveMedia(ctx, q, id, release.GetEdition().GetMedia())
}

func SavedRelease(ctx context.Context, q *db.Queries, reference *centralv1.MusicBrainzReference) (uuid.UUID, error) {
	if reference.GetRecordingId() != "" {
		recordingID, err := uuid.Parse(reference.GetRecordingId())
		if err != nil {
			return uuid.Nil, err
		}
		return q.TrackReleaseID(ctx, &recordingID)
	}
	groupID, groupErr := uuid.Parse(reference.GetReleaseGroupId())
	editionID, editionErr := optionalID(reference.GetEditionId())
	if err := errors.Join(groupErr, editionErr); err != nil {
		return uuid.Nil, err
	}
	return q.AlbumID(ctx, db.AlbumIDParams{ReleaseGroupID: groupID, EditionID: editionID})
}

func albumRow(release *metadatav1.Release, requested Edition) (db.InsertAlbumParams, error) {
	groupID, err := uuid.Parse(release.GetId())
	if err != nil {
		return db.InsertAlbumParams{}, err
	}
	editionID, err := optionalID(requested.ID)
	if err != nil {
		return db.InsertAlbumParams{}, err
	}
	title, disambiguation, released := release.GetTitle(), release.GetDisambiguation(), release.GetFirstReleaseDate()
	if editionID != nil {
		edition := release.GetEdition()
		if edition.GetId() != editionID.String() {
			return db.InsertAlbumParams{}, fmt.Errorf("release %s: %w: got %q, want %q", release.GetId(), ErrOtherEdition, edition.GetId(), requested.ID)
		}
		title, disambiguation, released = edition.GetTitle(), edition.GetDisambiguation(), edition.GetDate()
	}
	releaseDate, releaseErr := api.DateText("release_date", released)
	firstDate, firstErr := api.DateText("first_release_date", release.GetFirstReleaseDate())
	if err := errors.Join(releaseErr, firstErr); err != nil {
		return db.InsertAlbumParams{}, err
	}
	var rating *float64
	if release.GetRating() != nil {
		rating = &release.GetRating().Value
	}
	return db.InsertAlbumParams{
		ReleaseGroupID: groupID, EditionID: editionID, Title: title, Type: albumType(release.GetPrimaryType()),
		SecondaryTypes: append([]string{}, release.GetSecondaryTypes()...), ReleaseDate: releaseDate, FirstReleaseDate: firstDate,
		Disambiguation: disambiguation, EditionNote: requested.Note, DescriptionText: release.GetDescription().GetText(),
		DescriptionSourceUrl: api.WebURLOrNone(release.GetDescription().GetSourceUrl()), DescriptionLicense: release.GetDescription().GetLicense(),
		ListenCount: release.GetListeningStats().GetListenCount(), ListenerCount: release.GetListeningStats().GetListenerCount(),
		MusicbrainzRating: rating, MusicbrainzVotes: release.GetRating().GetVotes(), CoverArtUrl: release.GetCoverArtUrl(),
		MissingFields: missingFields(release),
	}, nil
}

func missingFields(release *metadatav1.Release) []string {
	missing := []string{}
	for _, source := range release.GetUnavailableSources() {
		switch source {
		case metadatav1.Source_SOURCE_LISTENBRAINZ:
			missing = append(missing, "listen_count", "listener_count")
		case metadatav1.Source_SOURCE_WIKIPEDIA:
			missing = append(missing, "description")
		}
	}
	return missing
}

func SaveTrack(ctx context.Context, q *db.Queries, recording *metadatav1.Recording, releaseGroupID string) (uuid.UUID, error) {
	groupID, groupErr := uuid.Parse(releaseGroupID)
	recordingID, recordingErr := uuid.Parse(recording.GetId())
	released, dateErr := api.DateText("first_release_date", recording.GetFirstReleaseDate())
	if err := errors.Join(groupErr, recordingErr, dateErr); err != nil {
		return uuid.Nil, err
	}
	id := uuid.Must(uuid.NewV7())
	created, err := q.InsertTrackRelease(ctx, db.InsertTrackReleaseParams{
		ID: id, ReleaseGroupID: groupID, RecordingID: &recordingID, Title: recording.GetTitle(), ReleaseDate: released,
		Disambiguation: recording.GetDisambiguation(), DurationMs: milliseconds(recording.GetDuration()),
	})
	if err != nil {
		return uuid.Nil, err
	}
	if created == 0 {
		return q.TrackReleaseID(ctx, &recordingID)
	}
	return id, saveCredits(ctx, q, id, recording.GetArtistCredits())
}

func AddTag(ctx context.Context, q *db.Queries, releaseID uuid.UUID, name, source string) error {
	tagID, err := ImportedTag(ctx, q, name)
	if err != nil || tagID == nil {
		return err
	}
	return q.InsertReleaseTag(ctx, db.InsertReleaseTagParams{ReleaseID: releaseID, TagID: *tagID, Source: source})
}

func ImportedTag(ctx context.Context, q *db.Queries, name string) (*uuid.UUID, error) {
	if err := q.KeepOldTagNames(ctx); err != nil {
		return nil, err
	}
	known, err := q.TagOfOldName(ctx, name)
	if !errors.Is(err, pgx.ErrNoRows) {
		return known, err
	}
	id, err := q.UpsertTag(ctx, db.UpsertTagParams{ID: uuid.Must(uuid.NewV7()), Name: name})
	return &id, err
}

func TagByHand(ctx context.Context, q *db.Queries, name string) (uuid.UUID, error) {
	if err := q.LockOldTagNames(ctx); err != nil {
		return uuid.Nil, err
	}
	known, err := q.TagOfOldName(ctx, name)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	if known != nil {
		return *known, nil
	}
	if err := q.DeleteOldTagName(ctx, name); err != nil {
		return uuid.Nil, err
	}
	return q.UpsertTag(ctx, db.UpsertTagParams{ID: uuid.Must(uuid.NewV7()), Name: name})
}

type link interface {
	GetType() string
	GetUrl() string
}

func WebLinks[L link](links []L) []L {
	var kept []L
	for _, link := range links {
		if api.IsWebURL(link.GetUrl()) {
			kept = append(kept, link)
		}
	}
	return kept
}

func saveLinks[L link](ctx context.Context, q *db.Queries, releaseID uuid.UUID, links []L) error {
	for i, link := range WebLinks(links) {
		if err := q.InsertReleaseLink(ctx, db.InsertReleaseLinkParams{ReleaseID: releaseID, Position: int32(i + 1), Type: link.GetType(), Url: link.GetUrl()}); err != nil {
			return err
		}
	}
	return nil
}

func saveGenres(ctx context.Context, q *db.Queries, releaseID uuid.UUID, genres []*metadatav1.Genre) error {
	for _, genre := range genres {
		if err := AddTag(ctx, q, releaseID, genre.GetName(), "musicbrainz"); err != nil {
			return err
		}
	}
	return nil
}

func saveCredits(ctx context.Context, q *db.Queries, releaseID uuid.UUID, credits []*metadatav1.ArtistCredit) error {
	for i, credit := range credits {
		artistID, err := saveArtist(ctx, q, credit)
		if err != nil {
			return err
		}
		if err := q.InsertReleaseCredit(ctx, db.InsertReleaseCreditParams{
			ReleaseID: releaseID, Position: int32(i + 1), ArtistID: artistID, Name: credit.GetName(), JoinPhrase: credit.GetJoinPhrase(),
		}); err != nil {
			return err
		}
	}
	return nil
}

func saveArtist(ctx context.Context, q *db.Queries, credit *metadatav1.ArtistCredit) (uuid.UUID, error) {
	musicBrainzID, err := uuid.Parse(credit.GetArtistId())
	if err != nil {
		return uuid.Nil, err
	}
	return q.UpsertArtist(ctx, db.UpsertArtistParams{ID: uuid.Must(uuid.NewV7()), MusicbrainzID: musicBrainzID, Name: credit.GetName()})
}

func saveMedia(ctx context.Context, q *db.Queries, releaseID uuid.UUID, media []*metadatav1.Medium) error {
	for _, medium := range media {
		if err := q.InsertMedium(ctx, db.InsertMediumParams{
			ReleaseID: releaseID, Position: medium.GetPosition(), Format: medium.GetFormat(), Title: medium.GetTitle(),
		}); err != nil {
			return err
		}
		for _, track := range medium.GetTracks() {
			recordingID, err := optionalID(track.GetRecordingId())
			if err != nil {
				return err
			}
			if err := q.InsertTrack(ctx, db.InsertTrackParams{
				ReleaseID: releaseID, MediumPosition: medium.GetPosition(), Position: track.GetPosition(), Number: track.GetNumber(),
				Title: track.GetTitle(), DurationMs: milliseconds(track.GetDuration()), RecordingID: recordingID,
			}); err != nil {
				return err
			}
			for i, credit := range track.GetArtistCredits() {
				artistID, err := saveArtist(ctx, q, credit)
				if err != nil {
					return err
				}
				if err := q.InsertTrackCredit(ctx, db.InsertTrackCreditParams{
					ReleaseID: releaseID, MediumPosition: medium.GetPosition(), TrackPosition: track.GetPosition(), Position: int32(i + 1),
					ArtistID: artistID, Name: credit.GetName(), JoinPhrase: credit.GetJoinPhrase(),
				}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func albumType(t metadatav1.ReleaseType) string {
	switch t {
	case metadatav1.ReleaseType_RELEASE_TYPE_ALBUM:
		return "album"
	case metadatav1.ReleaseType_RELEASE_TYPE_EP:
		return "ep"
	case metadatav1.ReleaseType_RELEASE_TYPE_SINGLE:
		return "single"
	case metadatav1.ReleaseType_RELEASE_TYPE_BROADCAST:
		return "broadcast"
	default:
		return "other"
	}
}

func milliseconds(d *durationpb.Duration) *int64 {
	if ms := d.AsDuration().Milliseconds(); ms > 0 {
		return &ms
	}
	return nil
}

func optionalID(value string) (*uuid.UUID, error) {
	if value == "" {
		return nil, nil
	}
	id, err := uuid.Parse(value)
	return &id, err
}
