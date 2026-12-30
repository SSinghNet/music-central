package ingest

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/priority"
	"github.com/SSinghNet/music-central/internal/queue"
	"github.com/SSinghNet/music-central/internal/store"
)

func (w *Worker) DescribeOneArtist(ctx context.Context) (bool, error) {
	due, err := w.queries.ClaimArtistWithoutDetails(ctx, w.timing.ArtistRetry.Seconds())
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	callCtx, cancel := context.WithTimeout(priority.Background(ctx), w.timing.Call)
	defer cancel()
	resp, err := w.metadata.GetArtist(callCtx, &metadatav1.GetArtistRequest{Id: due.MusicbrainzID.String()})
	if err == nil {
		err = database.InTransaction(ctx, w.pool, func(q *db.Queries) error {
			return saveArtistDetails(ctx, q, due.ID, due.Name, resp.GetArtist())
		})
	}
	if err != nil {
		err = w.giveUp(ctx, queue.ArtistDetails, due.ID, err, func(q *db.Queries) (int64, error) {
			return q.GiveUpArtistDetails(ctx, db.GiveUpArtistDetailsParams{ID: due.ID, ClaimedUntil: due.DetailsDueAt})
		})
		return true, fmt.Errorf("%s: %w", due.Name, err)
	}
	return true, nil
}

func saveArtistDetails(ctx context.Context, q *db.Queries, id uuid.UUID, savedName string, artist *metadatav1.Artist) error {
	begin, beginErr := api.DateText("begin_date", artist.GetBeginDate())
	end, endErr := api.DateText("end_date", artist.GetEndDate())
	if err := errors.Join(beginErr, endErr); err != nil {
		return err
	}
	complete := !slices.Contains(artist.GetUnavailableSources(), metadatav1.Source_SOURCE_WIKIPEDIA)
	if err := q.SetArtistDetails(ctx, db.SetArtistDetailsParams{
		ID: id, Name: cmp.Or(artist.GetName(), savedName), SortName: artist.GetSortName(), Type: store.ArtistTypeName(artist.GetType()), Disambiguation: artist.GetDisambiguation(),
		Country: artist.GetCountry(), BeginDate: begin, EndDate: end, Ended: artist.GetEnded(),
		BioText: artist.GetBio().GetText(), BioSourceUrl: api.WebURLOrNone(artist.GetBio().GetSourceUrl()), BioLicense: artist.GetBio().GetLicense(),
		Complete: complete,
	}); err != nil {
		return err
	}
	if err := queue.Clear(ctx, q, queue.ArtistDetails, id); err != nil {
		return err
	}
	if artist.GetImageUrl() != "" || complete {
		if err := images.SetArtistImageSource(ctx, q, id, artist); err != nil {
			return err
		}
	}
	if err := q.DeleteArtistLinks(ctx, id); err != nil {
		return err
	}
	for i, link := range store.WebLinks(artist.GetLinks()) {
		if err := q.InsertArtistLink(ctx, db.InsertArtistLinkParams{ArtistID: id, Position: int32(i + 1), Type: link.GetType(), Url: link.GetUrl()}); err != nil {
			return err
		}
	}
	return nil
}
