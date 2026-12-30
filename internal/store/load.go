package store

import (
	"context"
	"strings"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database/db"
)

const mostListCovers = 4

type View struct{ ImagesURL string }

func (v View) ImageURL(key string) string {
	if key == "" || v.ImagesURL == "" {
		return ""
	}
	return strings.TrimSuffix(v.ImagesURL, "/") + "/" + key
}

func (v View) Summaries(ctx context.Context, q *db.Queries, ids []uuid.UUID) ([]*centralv1.ReleaseSummary, error) {
	byID, err := v.SummariesByID(ctx, q, ids)
	return inOrder(ids, byID), err
}

func (v View) SummariesByID(ctx context.Context, q *db.Queries, ids []uuid.UUID) (map[uuid.UUID]*centralv1.ReleaseSummary, error) {
	summaries := map[uuid.UUID]*centralv1.ReleaseSummary{}
	if len(ids) == 0 {
		return summaries, nil
	}
	rows, err := q.ReleaseSummaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	credits, err := credits(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	tags, err := releaseTags(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		summaries[row.ID] = &centralv1.ReleaseSummary{
			Id: row.ID.String(), Title: row.Title, ArtistCredits: credits[row.ID], Type: ReleaseType(row.Type),
			ReleaseDate: api.Date(row.ReleaseDate), Disambiguation: row.Disambiguation, EditionNote: row.EditionNote,
			AverageScore: average(row.AverageScore, row.ReviewCount), CoverUrl: v.ImageURL(row.CoverKey), SmallCoverUrl: v.ImageURL(row.SmallCoverKey), Tags: tags[row.ID],
		}
	}
	return summaries, nil
}

func (v View) Release(ctx context.Context, q *db.Queries, id uuid.UUID) (*centralv1.Release, error) {
	row, err := q.GetRelease(ctx, id)
	if err != nil {
		return nil, api.OrNotFound(err, "release")
	}
	release := &centralv1.Release{
		Id: id.String(), Title: row.Title, Type: ReleaseType(row.Type), SecondaryTypes: row.SecondaryTypes,
		ReleaseDate: api.Date(row.ReleaseDate), FirstReleaseDate: api.Date(row.FirstReleaseDate),
		Disambiguation: row.Disambiguation, EditionNote: row.EditionNote, Duration: api.Duration(row.DurationMs),
		CoverUrl: v.ImageURL(row.CoverKey), SmallCoverUrl: v.ImageURL(row.SmallCoverKey),
		Description: SourcedText(row.DescriptionText, row.DescriptionSourceUrl, row.DescriptionLicense),
		Stats: &centralv1.ReleaseStats{
			ReviewCount: row.ReviewCount, AverageScore: average(row.AverageScore, row.ReviewCount),
			ListenCount: row.ListenCount, ListenerCount: row.ListenerCount,
			MusicbrainzRating: row.MusicbrainzRating, MusicbrainzVotes: row.MusicbrainzVotes,
		},
		Musicbrainz: &centralv1.MusicBrainzReference{
			ReleaseGroupId: row.ReleaseGroupID.String(), EditionId: idText(row.EditionID), RecordingId: idText(row.RecordingID),
		},
	}
	byRelease, err := credits(ctx, q, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	release.ArtistCredits = byRelease[id]
	links, err := q.ReleaseLinks(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, link := range links {
		release.Links = append(release.Links, &centralv1.Link{Type: link.Type, Url: link.Url})
	}
	tags, err := q.OneReleaseTags(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, tag := range tags {
		release.Tags = append(release.Tags, &centralv1.ReleaseTag{Id: tag.ID.String(), Name: tag.Name, Source: TagSource(tag.Source)})
	}
	if release.RecordLabels, err = releaseRecordLabels(ctx, q, id); err != nil {
		return nil, err
	}
	if release.Media, err = media(ctx, q, id); err != nil {
		return nil, err
	}
	mentions, err := q.ReleaseNewMusic(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, mention := range mentions {
		release.NewMusic = append(release.NewMusic, &centralv1.NewMusicMention{
			Id: mention.ID.String(), Source: mention.Source, Link: mention.Link,
			PublishDate: timestamppb.New(mention.PublishDate), SpecialLabel: mention.SpecialLabel,
		})
	}
	if row.RecordingID != nil {
		return release, nil
	}
	others, err := q.OtherEditionIDs(ctx, db.OtherEditionIDsParams{ReleaseGroupID: row.ReleaseGroupID, ID: id})
	if err != nil {
		return nil, err
	}
	release.OtherEditions, err = v.Summaries(ctx, q, others)
	return release, err
}

func (v View) Artist(ctx context.Context, q *db.Queries, id uuid.UUID) (*centralv1.Artist, error) {
	row, err := q.GetArtist(ctx, id)
	if err != nil {
		return nil, api.OrNotFound(err, "artist")
	}
	links, err := q.ArtistLinks(ctx, id)
	if err != nil {
		return nil, err
	}
	artist := &centralv1.Artist{
		Id: id.String(), Name: row.Name, SortName: row.SortName, Type: ArtistType(row.Type), Disambiguation: row.Disambiguation, Country: row.Country,
		BeginDate: api.Date(row.BeginDate), EndDate: api.Date(row.EndDate), Ended: row.Ended,
		Bio: SourcedText(row.BioText, row.BioSourceUrl, row.BioLicense), MusicbrainzId: row.MusicbrainzID.String(),
	}
	if row.ImageKey != "" {
		artist.ImageUrl = v.ImageURL(row.ImageKey)
		artist.ImageCredit = &centralv1.ImageCredit{
			Author: row.ImageAuthor, License: row.ImageLicense, LicenseUrl: row.ImageLicenseUrl, SourceUrl: row.ImagePageUrl,
		}
	}
	for _, link := range links {
		artist.Links = append(artist.Links, &centralv1.Link{Type: link.Type, Url: link.Url})
	}
	return artist, nil
}

func (v View) Artists(ctx context.Context, q *db.Queries, ids []uuid.UUID) ([]*centralv1.ArtistSummary, error) {
	rows, err := q.ArtistsByID(ctx, ids)
	artists := map[uuid.UUID]*centralv1.ArtistSummary{}
	for _, row := range rows {
		artist := &centralv1.ArtistSummary{Id: row.ID.String(), Name: row.Name, Disambiguation: row.Disambiguation, ImageUrl: v.ImageURL(row.ImageKey)}
		if row.ImageKey != "" {
			artist.ImageCredit = &centralv1.ImageCredit{
				Author: row.ImageAuthor, License: row.ImageLicense, LicenseUrl: row.ImageLicenseUrl, SourceUrl: row.ImagePageUrl,
			}
		}
		artists[row.ID] = artist
	}
	return inOrder(ids, artists), err
}

func Tags(ctx context.Context, q *db.Queries, ids []uuid.UUID) ([]*centralv1.Tag, error) {
	rows, err := q.TagsByID(ctx, ids)
	tags := map[uuid.UUID]*centralv1.Tag{}
	for _, row := range rows {
		tags[row.ID] = &centralv1.Tag{Id: row.ID.String(), Name: row.Name, ReleaseCount: row.ReleaseCount}
	}
	return inOrder(ids, tags), err
}

func (v View) Users(ctx context.Context, q *db.Queries, ids []uuid.UUID) (map[uuid.UUID]*centralv1.UserSummary, error) {
	rows, err := q.UsersByID(ctx, ids)
	users := map[uuid.UUID]*centralv1.UserSummary{}
	for _, row := range rows {
		users[row.ID] = &centralv1.UserSummary{Id: row.ID.String(), Username: row.Username, DisplayName: row.DisplayName, PictureUrl: v.ImageURL(row.PictureKey)}
	}
	return users, err
}

func (v View) Lists(ctx context.Context, q *db.Queries, ids []uuid.UUID) ([]*centralv1.List, error) {
	rows, err := q.ListsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	var owners []uuid.UUID
	for _, row := range rows {
		owners = append(owners, row.UserID)
	}
	users, err := v.Users(ctx, q, owners)
	if err != nil {
		return nil, err
	}
	covers, err := q.ListCoverKeys(ctx, db.ListCoverKeysParams{ListIds: ids, MostCovers: mostListCovers})
	if err != nil {
		return nil, err
	}
	lists := map[uuid.UUID]*centralv1.List{}
	for _, row := range rows {
		lists[row.ID] = &centralv1.List{
			Id: row.ID.String(), User: users[row.UserID], Name: row.Name, Description: row.Description, ItemCount: row.ItemCount,
			CreatedAt: timestamppb.New(row.CreatedAt), UpdatedAt: timestamppb.New(row.UpdatedAt),
		}
	}
	for _, cover := range covers {
		if address := v.ImageURL(cover.ObjectKey); address != "" && lists[cover.ListID] != nil {
			lists[cover.ListID].CoverUrls = append(lists[cover.ListID].CoverUrls, address)
			lists[cover.ListID].SmallCoverUrls = append(lists[cover.ListID].SmallCoverUrls, v.ImageURL(cover.SmallKey))
		}
	}
	return inOrder(ids, lists), nil
}

func SourcedText(text, sourceURL, license string) *centralv1.SourcedText {
	if text == "" {
		return nil
	}
	return &centralv1.SourcedText{Text: text, SourceUrl: sourceURL, License: license}
}

func credits(ctx context.Context, q *db.Queries, ids []uuid.UUID) (map[uuid.UUID][]*centralv1.ArtistCredit, error) {
	rows, err := q.ReleaseCredits(ctx, ids)
	byRelease := map[uuid.UUID][]*centralv1.ArtistCredit{}
	for _, row := range rows {
		byRelease[row.ReleaseID] = append(byRelease[row.ReleaseID],
			&centralv1.ArtistCredit{ArtistId: row.ArtistID.String(), Name: row.Name, JoinPhrase: row.JoinPhrase})
	}
	return byRelease, err
}

func releaseTags(ctx context.Context, q *db.Queries, ids []uuid.UUID) (map[uuid.UUID][]*centralv1.ReleaseTag, error) {
	rows, err := q.ReleaseTags(ctx, ids)
	byRelease := map[uuid.UUID][]*centralv1.ReleaseTag{}
	for _, row := range rows {
		byRelease[row.ReleaseID] = append(byRelease[row.ReleaseID],
			&centralv1.ReleaseTag{Id: row.ID.String(), Name: row.Name, Source: TagSource(row.Source)})
	}
	return byRelease, err
}

func media(ctx context.Context, q *db.Queries, id uuid.UUID) ([]*centralv1.Medium, error) {
	mediumRows, err := q.ReleaseMedia(ctx, id)
	if err != nil {
		return nil, err
	}
	trackRows, err := q.ReleaseTracks(ctx, id)
	if err != nil {
		return nil, err
	}
	creditRows, err := q.ReleaseTrackCredits(ctx, id)
	if err != nil {
		return nil, err
	}

	type place struct{ medium, track int32 }
	credits := map[place][]*centralv1.ArtistCredit{}
	for _, row := range creditRows {
		at := place{row.MediumPosition, row.TrackPosition}
		credits[at] = append(credits[at], &centralv1.ArtistCredit{ArtistId: row.ArtistID.String(), Name: row.Name, JoinPhrase: row.JoinPhrase})
	}
	tracks := map[int32][]*centralv1.Track{}
	for _, row := range trackRows {
		tracks[row.MediumPosition] = append(tracks[row.MediumPosition], &centralv1.Track{
			Position: row.Position, Number: row.Number, Title: row.Title, Duration: api.Duration(row.DurationMs),
			ArtistCredits: credits[place{row.MediumPosition, row.Position}], RecordingId: idText(row.RecordingID),
		})
	}
	var out []*centralv1.Medium
	for _, row := range mediumRows {
		out = append(out, &centralv1.Medium{Position: row.Position, Format: row.Format, Title: row.Title, Tracks: tracks[row.Position]})
	}
	return out, nil
}

func average(score float64, reviews int32) *float64 {
	if reviews == 0 {
		return nil
	}
	return &score
}

func idText(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func inOrder[T any](ids []uuid.UUID, byID map[uuid.UUID]*T) []*T {
	var ordered []*T
	for _, id := range ids {
		if item, ok := byID[id]; ok {
			ordered = append(ordered, item)
		}
	}
	return ordered
}
