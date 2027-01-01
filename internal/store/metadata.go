package store

import (
	"cmp"
	"context"
	"slices"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/queue"
)

type Metadata struct {
	Fields      []string
	Unavailable []string

	row      db.InsertAlbumParams
	duration *int64
	credits  []*metadatav1.ArtistCredit
	links    []*metadatav1.Link
	genres   []*metadatav1.Genre
	media    []*metadatav1.Medium
	labels   []*metadatav1.Label
}

func MetadataFields(track bool) []string {
	fields := []string{"title", "artist_credits", "release_date", "first_release_date", "disambiguation"}
	if track {
		return append(fields, "duration")
	}
	return append(fields, "type", "secondary_types", "tags", "links", "description",
		"listen_count", "listener_count", "musicbrainz_rating", "musicbrainz_votes", "media", "record_labels")
}

func AlbumMetadata(release *metadatav1.Release, editionID string) (*Metadata, error) {
	row, err := albumRow(release, Edition{ID: editionID})
	if err != nil {
		return nil, err
	}
	m := &Metadata{
		row: row, credits: release.GetArtistCredits(), links: release.GetLinks(), genres: release.GetGenres(), media: release.GetEdition().GetMedia(),
		labels: release.GetEdition().GetLabels(), Unavailable: row.MissingFields,
	}
	m.Fields = slices.DeleteFunc(MetadataFields(false), func(name string) bool { return slices.Contains(m.Unavailable, name) })
	return m, nil
}

func TrackMetadata(recording *metadatav1.Recording) (*Metadata, error) {
	released, err := api.DateText("first_release_date", recording.GetFirstReleaseDate())
	if err != nil {
		return nil, err
	}
	return &Metadata{
		Fields: MetadataFields(true),
		row: db.InsertAlbumParams{
			Title: recording.GetTitle(), Type: "track", ReleaseDate: released, FirstReleaseDate: released, Disambiguation: recording.GetDisambiguation(),
		},
		duration: milliseconds(recording.GetDuration()), credits: recording.GetArtistCredits(),
	}, nil
}

func (m *Metadata) Genres(ctx context.Context, q *db.Queries) ([]string, error) {
	names := []string{}
	for _, genre := range m.genres {
		names = append(names, genre.GetName())
	}
	return q.NamesAfterTagChanges(ctx, names)
}

func (m *Metadata) Release(ctx context.Context, q *db.Queries) (*centralv1.Release, error) {
	allCredits := [][]*metadatav1.ArtistCredit{m.credits}
	for _, medium := range m.media {
		for _, track := range medium.GetTracks() {
			allCredits = append(allCredits, track.GetArtistCredits())
		}
	}
	credits, err := CatalogCredits(ctx, q, allCredits...)
	if err != nil {
		return nil, err
	}
	release := &centralv1.Release{
		Title: m.row.Title, ArtistCredits: credits(m.credits), Type: ReleaseType(m.row.Type), SecondaryTypes: m.row.SecondaryTypes,
		ReleaseDate: api.Date(textOrEmpty(m.row.ReleaseDate)), FirstReleaseDate: api.Date(textOrEmpty(m.row.FirstReleaseDate)),
		Disambiguation: m.row.Disambiguation, Duration: api.Duration(m.duration),
		Description: SourcedText(m.row.DescriptionText, m.row.DescriptionSourceUrl, m.row.DescriptionLicense),
		Stats: &centralv1.ReleaseStats{
			ListenCount: m.row.ListenCount, ListenerCount: m.row.ListenerCount,
			MusicbrainzRating: m.row.MusicbrainzRating, MusicbrainzVotes: m.row.MusicbrainzVotes,
		},
	}
	for _, link := range WebLinks(m.links) {
		release.Links = append(release.Links, &centralv1.Link{Type: link.GetType(), Url: link.GetUrl()})
	}
	if release.RecordLabels, err = catalogRecordLabels(ctx, q, m.labels); err != nil {
		return nil, err
	}
	for _, source := range m.media {
		medium := &centralv1.Medium{Position: source.GetPosition(), Format: source.GetFormat(), Title: source.GetTitle()}
		for _, track := range source.GetTracks() {
			medium.Tracks = append(medium.Tracks, &centralv1.Track{
				Position: track.GetPosition(), Number: track.GetNumber(), Title: track.GetTitle(),
				Duration: api.Duration(milliseconds(track.GetDuration())), ArtistCredits: credits(track.GetArtistCredits()), RecordingId: track.GetRecordingId(),
			})
		}
		slices.SortFunc(medium.Tracks, func(a, b *centralv1.Track) int { return cmp.Compare(a.Position, b.Position) })
		release.Media = append(release.Media, medium)
	}
	slices.SortFunc(release.Media, func(a, b *centralv1.Medium) int { return cmp.Compare(a.Position, b.Position) })
	return release, nil
}

func (m *Metadata) Apply(ctx context.Context, q *db.Queries, id uuid.UUID, fields []string) error {
	change := db.UpdateReleaseFieldsParams{ID: id}
	for _, field := range fields {
		var err error
		switch field {
		case "title":
			change.Title = &m.row.Title
		case "type":
			change.Type = &m.row.Type
		case "secondary_types":
			change.SecondaryTypes = m.row.SecondaryTypes
		case "release_date":
			change.SetReleaseDate, change.ReleaseDate = true, m.row.ReleaseDate
		case "first_release_date":
			change.SetFirstReleaseDate, change.FirstReleaseDate = true, m.row.FirstReleaseDate
		case "disambiguation":
			change.Disambiguation = &m.row.Disambiguation
		case "duration":
			change.SetDuration, change.DurationMs = true, m.duration
		case "description":
			change.DescriptionText, change.DescriptionSourceUrl, change.DescriptionLicense = &m.row.DescriptionText, &m.row.DescriptionSourceUrl, &m.row.DescriptionLicense
		case "listen_count":
			change.ListenCount = &m.row.ListenCount
		case "listener_count":
			change.ListenerCount = &m.row.ListenerCount
		case "musicbrainz_rating":
			change.SetMusicbrainzRating, change.MusicbrainzRating = true, m.row.MusicbrainzRating
		case "musicbrainz_votes":
			change.MusicbrainzVotes = &m.row.MusicbrainzVotes
		case "artist_credits":
			if err = q.DeleteReleaseCredits(ctx, id); err == nil {
				err = saveCredits(ctx, q, id, m.credits)
			}
		case "links":
			err = ReplaceLinks(ctx, q, id, m.links)
		case "tags":
			if err = q.KeepOldTagNames(ctx); err != nil {
				return err
			}
			if err = q.DeleteMusicBrainzReleaseTags(ctx, id); err == nil {
				err = saveGenres(ctx, q, id, m.genres)
			}
		case "record_labels":
			err = SaveRecordLabels(ctx, q, id, m.labels)
		case "media":
			if err = q.DeleteReleaseMedia(ctx, id); err == nil {
				err = saveMedia(ctx, q, id, m.media)
			}
		}
		if err != nil {
			return err
		}
	}
	if err := q.UpdateReleaseFields(ctx, change); err != nil {
		return err
	}
	return FieldsNoLongerMissing(ctx, q, id, fields)
}

func FieldsNoLongerMissing(ctx context.Context, q *db.Queries, id uuid.UUID, fields []string) error {
	left, err := q.FieldsNoLongerMissing(ctx, db.FieldsNoLongerMissingParams{ID: id, Fields: append([]string{}, fields...)})
	if err != nil || left > 0 {
		return err
	}
	return queue.Clear(ctx, q, queue.ReleaseDetails, id)
}

func ReplaceLinks[L link](ctx context.Context, q *db.Queries, id uuid.UUID, links []L) error {
	if err := q.DeleteReleaseLinks(ctx, id); err != nil {
		return err
	}
	return saveLinks(ctx, q, id, links)
}

func ReplaceCredits(ctx context.Context, q *db.Queries, id uuid.UUID, credits []db.InsertReleaseCreditParams) error {
	if err := q.DeleteReleaseCredits(ctx, id); err != nil {
		return err
	}
	for i, credit := range credits {
		credit.ReleaseID, credit.Position = id, int32(i+1)
		if err := q.InsertReleaseCredit(ctx, credit); err != nil {
			return err
		}
	}
	return nil
}

func CatalogCredits(ctx context.Context, q *db.Queries, lists ...[]*metadatav1.ArtistCredit) (func([]*metadatav1.ArtistCredit) []*centralv1.ArtistCredit, error) {
	wanted := []uuid.UUID{}
	for _, credits := range lists {
		for _, credit := range credits {
			if id, err := uuid.Parse(credit.GetArtistId()); err == nil {
				wanted = append(wanted, id)
			}
		}
	}
	rows, err := q.ArtistIDsByMusicBrainzID(ctx, wanted)
	if err != nil {
		return nil, err
	}
	catalogIDs := map[string]string{}
	for _, row := range rows {
		catalogIDs[row.MusicbrainzID.String()] = row.ID.String()
	}
	return func(credits []*metadatav1.ArtistCredit) []*centralv1.ArtistCredit {
		var out []*centralv1.ArtistCredit
		for _, credit := range credits {
			out = append(out, &centralv1.ArtistCredit{ArtistId: catalogIDs[credit.GetArtistId()], Name: credit.GetName(), JoinPhrase: credit.GetJoinPhrase()})
		}
		return out
	}, nil
}

func textOrEmpty(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
