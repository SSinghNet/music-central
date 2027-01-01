package spotify

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	metadatav1 "github.com/SSinghNet/music-contracts/gen/go/music/metadata/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/resolve"
	"github.com/SSinghNet/music-central/internal/store"
)

const (
	playsLifetime       = 30 * time.Second
	expiryMargin        = time.Minute
	longestCode         = 4000
	longestName         = 500
	mostArtists         = 50
	concurrentRefreshes = 4
)

var (
	errNotSetUp  = status.Error(codes.Unimplemented, "Spotify is not set up on this server")
	errNotLinked = notLinked()
)

type Service struct {
	pb.UnimplementedSpotifyServiceServer
	pool       *database.Pool
	queries    *db.Queries
	resolver   *resolve.Resolver
	sealer     *sealer
	client     *client
	view       store.View
	refreshing api.Slots

	mu    sync.Mutex
	plays map[uuid.UUID]*pb.ListSpotifyPlaysResponse
}

func NewService(pool *database.Pool, signer *auth.Signer, resolver *resolve.Resolver, app *App, view store.View) (*Service, error) {
	s := &Service{
		pool: pool, queries: db.New(pool), resolver: resolver, view: view, refreshing: api.NewSlots(concurrentRefreshes),
		plays: map[uuid.UUID]*pb.ListSpotifyPlaysResponse{},
	}
	if app == nil {
		return s, nil
	}
	if err := app.Check(); err != nil {
		return nil, err
	}
	var err error
	s.client = newClient(*app)
	s.sealer, err = newSealer(signer.DeriveKey)
	return s, err
}

func (s *Service) user(ctx context.Context) (uuid.UUID, error) {
	if s.client == nil {
		return uuid.Nil, errNotSetUp
	}
	user, err := auth.CurrentUser(ctx)
	return user.ID, err
}

func (s *Service) GetSpotifyLink(ctx context.Context, _ *pb.GetSpotifyLinkRequest) (*pb.GetSpotifyLinkResponse, error) {
	if s.client == nil {
		return &pb.GetSpotifyLinkResponse{}, nil
	}
	user, err := s.user(ctx)
	if err != nil {
		return nil, err
	}
	link, err := s.queries.SpotifyLink(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return &pb.GetSpotifyLinkResponse{Available: true}, nil
	}
	if err != nil {
		return nil, err
	}
	return &pb.GetSpotifyLinkResponse{Available: true, Linked: true, LinkedAt: timestamppb.New(link.LinkedAt)}, nil
}

func (s *Service) StartSpotifyLink(ctx context.Context, _ *pb.StartSpotifyLinkRequest) (*pb.StartSpotifyLinkResponse, error) {
	user, err := s.user(ctx)
	if err != nil {
		return nil, err
	}
	return &pb.StartSpotifyLinkResponse{AuthorizeUrl: s.client.app.authorizeURL(s.sealer.state(user, time.Now()))}, nil
}

func (s *Service) CompleteSpotifyLink(ctx context.Context, req *pb.CompleteSpotifyLinkRequest) (*pb.CompleteSpotifyLinkResponse, error) {
	user, err := s.user(ctx)
	if err != nil {
		return nil, err
	}
	code, err := api.Text("code", req.GetCode(), 1, longestCode)
	if err != nil {
		return nil, err
	}
	if !s.sealer.stateIsValid(user, req.GetState(), time.Now()) {
		return nil, api.Invalid("state", "is not valid for this user or has expired, start linking again")
	}
	granted, err := s.client.exchange(ctx, code)
	if errors.Is(err, errRejectedGrant) {
		return nil, api.Invalid("code", "was rejected by Spotify, start linking again")
	}
	if err != nil {
		return nil, publicError(err)
	}
	if granted.refresh == "" {
		return nil, publicError(errors.New("no refresh token was returned"))
	}
	err = s.queries.PutSpotifyLink(ctx, db.PutSpotifyLinkParams{
		UserID: user, ID: uuid.Must(uuid.NewV7()), AccessToken: s.sealer.seal(user, granted.access),
		AccessTokenExpiresAt: granted.expires, RefreshToken: s.sealer.seal(user, granted.refresh),
	})
	if err != nil {
		return nil, err
	}
	return &pb.CompleteSpotifyLinkResponse{}, nil
}

func (s *Service) DeleteSpotifyLink(ctx context.Context, _ *pb.DeleteSpotifyLinkRequest) (*pb.DeleteSpotifyLinkResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	link, err := s.queries.SpotifyLink(ctx, user.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return &pb.DeleteSpotifyLinkResponse{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := s.queries.DeleteSpotifyLink(ctx, user.ID); err != nil {
		return nil, err
	}
	s.forget(link.ID)
	return &pb.DeleteSpotifyLinkResponse{}, nil
}

func (s *Service) ListSpotifyPlays(ctx context.Context, _ *pb.ListSpotifyPlaysRequest) (*pb.ListSpotifyPlaysResponse, error) {
	user, err := s.user(ctx)
	if err != nil {
		return nil, err
	}
	link, err := s.link(ctx, user)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	recent := s.plays[link]
	s.mu.Unlock()
	if recent != nil {
		return recent, nil
	}
	token, err := s.accessToken(ctx, user, "")
	if err != nil {
		return nil, err
	}
	plays, err := s.client.plays(ctx, token)
	if errors.Is(err, errRejectedToken) {
		if token, err = s.accessToken(ctx, user, token); err != nil {
			return nil, err
		}
		plays, err = s.client.plays(ctx, token)
	}
	if err != nil {
		return nil, publicError(err)
	}
	s.mu.Lock()
	s.plays[link] = plays
	s.mu.Unlock()
	time.AfterFunc(playsLifetime, func() { s.forget(link) })
	return plays, nil
}

func (s *Service) forget(link uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.plays, link)
}

func (s *Service) link(ctx context.Context, user uuid.UUID) (uuid.UUID, error) {
	link, err := s.queries.SpotifyLink(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errNotLinked
	}
	return link.ID, err
}

func (s *Service) accessToken(ctx context.Context, user uuid.UUID, rejected string) (string, error) {
	stored, err := s.queries.SpotifyAccessToken(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotLinked
	}
	if err != nil {
		return "", err
	}
	if valid := s.validToken(user, stored.AccessToken, stored.AccessTokenExpiresAt, rejected); valid != "" {
		return valid, nil
	}
	release, err := s.refreshing.Take(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	var token string
	ended := false
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		row, err := q.LockSpotifyLink(ctx, user)
		if errors.Is(err, pgx.ErrNoRows) {
			ended = true
			return nil
		}
		if err != nil {
			return err
		}
		if token = s.validToken(user, row.AccessToken, row.AccessTokenExpiresAt, rejected); token != "" {
			return nil
		}
		refresh, err := s.sealer.open(user, row.RefreshToken)
		if err != nil {
			log.Printf("spotify: %v, so the link was removed", err)
			ended = true
			return q.DeleteSpotifyLink(ctx, user)
		}
		fresh, err := s.client.refresh(ctx, refresh)
		if errors.Is(err, errRejectedGrant) {
			ended = true
			return q.DeleteSpotifyLink(ctx, user)
		}
		if err != nil {
			return publicError(err)
		}
		token = fresh.access
		return q.UpdateSpotifyTokens(ctx, db.UpdateSpotifyTokensParams{
			UserID: user, AccessToken: s.sealer.seal(user, fresh.access), AccessTokenExpiresAt: fresh.expires, RefreshToken: s.sealer.seal(user, fresh.refresh),
		})
	})
	if err == nil && ended {
		err = errNotLinked
	}
	return token, err
}

func (s *Service) validToken(user uuid.UUID, sealed []byte, expires time.Time, rejected string) string {
	token, err := s.sealer.open(user, sealed)
	if err != nil || token == rejected || !time.Now().Add(expiryMargin).Before(expires) {
		return ""
	}
	return token
}

func (s *Service) AddSpotifyRelease(ctx context.Context, req *pb.AddSpotifyReleaseRequest) (*pb.AddSpotifyReleaseResponse, error) {
	user, err := s.user(ctx)
	if err != nil {
		return nil, err
	}
	match, err := matchRequest(req)
	if err != nil {
		return nil, err
	}
	if _, err := s.link(ctx, user); err != nil {
		return nil, err
	}
	save, err := s.resolver.Match(ctx, match)
	if errors.Is(err, resolve.ErrNoMatch) {
		return nil, status.Error(codes.NotFound, "MusicBrainz has no clear match for this yet")
	}
	if err != nil {
		return nil, resolve.PublicError(err)
	}
	var release *pb.Release
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		id, err := save(ctx, q)
		if errors.Is(err, pgx.ErrNoRows) {
			return status.Error(codes.Aborted, "the release was changed at the same time, try again")
		}
		if err != nil {
			return err
		}
		release, err = s.view.Release(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &pb.AddSpotifyReleaseResponse{Release: release}, nil
}

func matchRequest(req *pb.AddSpotifyReleaseRequest) (*metadatav1.MatchReleaseRequest, error) {
	title, err := api.Text("title", req.GetTitle(), 1, longestName)
	if err != nil {
		return nil, err
	}
	if len(req.GetArtists()) == 0 || len(req.GetArtists()) > mostArtists {
		return nil, api.Invalid("artists", "must have from 1 to %d names", mostArtists)
	}
	match := &metadatav1.MatchReleaseRequest{Title: title, ReferenceDate: req.GetReleaseDate()}
	for i, name := range req.GetArtists() {
		name, err := api.Text(fmt.Sprintf("artists[%d]", i), name, 1, longestName)
		if err != nil {
			return nil, err
		}
		match.Artists = append(match.Artists, name)
	}
	switch req.GetType() {
	case pb.ReleaseType_RELEASE_TYPE_ALBUM:
		match.Kind = metadatav1.ReleaseKind_RELEASE_KIND_ALBUM
	case pb.ReleaseType_RELEASE_TYPE_TRACK:
		match.Kind = metadatav1.ReleaseKind_RELEASE_KIND_TRACK
	default:
		return nil, api.Invalid("type", "must be album or track")
	}
	_, err = api.DateText("release_date", req.GetReleaseDate())
	return match, err
}

func notLinked() error {
	st := status.New(codes.FailedPrecondition, "Spotify is not linked, or the link has ended; link it again")
	detailed, err := st.WithDetails(&errdetails.ErrorInfo{Reason: "SPOTIFY_NOT_LINKED", Domain: "music-central"})
	if err != nil {
		return st.Err()
	}
	return detailed.Err()
}

func publicError(err error) error {
	var paused pausedError
	switch {
	case errors.As(err, &paused):
		limited := status.New(codes.ResourceExhausted, "Spotify is temporarily unavailable, try again later")
		detailed, detailErr := limited.WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(time.Until(paused.until).Truncate(time.Second) + time.Second)})
		if detailErr != nil {
			return limited.Err()
		}
		return detailed.Err()
	case errors.Is(err, errForbidden):
		return status.Error(codes.PermissionDenied, "Spotify refused; the Spotify account may not be on the app's user list, a permission may be missing, or the app's owner may not have Premium")
	case errors.Is(err, errRejectedToken):
		return errNotLinked
	case errors.Is(err, context.Canceled):
		return err
	default:
		log.Printf("spotify: %v", err)
		return status.Error(codes.Unavailable, "Spotify is not available, try again later")
	}
}
