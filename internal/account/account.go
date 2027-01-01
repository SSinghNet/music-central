package account

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/SSinghNet/music-central/internal/api"
	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database"
	"github.com/SSinghNet/music-central/internal/database/db"
	"github.com/SSinghNet/music-central/internal/images"
	"github.com/SSinghNet/music-central/internal/store"
)

const (
	shortestPassword = 10
	longestPassword  = 200
	longestName      = 100
	longestBio       = 2000
)

var (
	errLogin   = status.Error(codes.Unauthenticated, "username or password is wrong")
	errRefresh = status.Error(codes.Unauthenticated, "refresh token is not valid")
	usernames  = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{2,29}$`)
)

type Service struct {
	pb.UnimplementedAccountServiceServer
	pool    *database.Pool
	queries *db.Queries
	signer  *auth.Signer
	view    store.View
	images  *images.Library

	insecureCookies bool
	trustedProxies  int
}

func NewService(pool *database.Pool, signer *auth.Signer, view store.View, library *images.Library, insecureCookies bool, trustedProxies int) *Service {
	return &Service{pool: pool, queries: db.New(pool), signer: signer, view: view, images: library, insecureCookies: insecureCookies, trustedProxies: trustedProxies}
}

func (s *Service) Login(ctx context.Context, req *pb.LoginRequest) (*pb.LoginResponse, error) {
	if strings.TrimSpace(req.GetUsername()) == "" {
		return nil, api.Invalid("username", "is required")
	}
	if req.GetPassword() == "" {
		return nil, api.Invalid("password", "is required")
	}
	if req.GetRefreshTokenInCookie() {
		if err := checkJSON(ctx); err != nil {
			return nil, err
		}
	}
	username := strings.ToLower(strings.TrimSpace(req.GetUsername()))
	if len(req.GetPassword()) > longestPassword*4 || !usernames.MatchString(username) {
		return nil, errLogin
	}
	address := clientAddress(ctx, s.trustedProxies)
	if err := s.countLoginAddressAttempt(ctx, address); err != nil {
		return nil, err
	}
	if err := s.countLoginAttempt(ctx, username); err != nil {
		return nil, err
	}
	user, err := s.queries.ActiveUserCredentials(ctx, username)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := auth.SpendTimeAsIfVerifying(ctx, req.GetPassword()); err != nil {
			return nil, err
		}
		return nil, errLogin
	}
	if err != nil {
		return nil, err
	}
	ok, err := auth.VerifyPassword(ctx, user.PasswordHash, req.GetPassword())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errLogin
	}
	var tokens *pb.Tokens
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.LockUserWithPassword(ctx, db.LockUserWithPasswordParams(user)); errors.Is(err, pgx.ErrNoRows) {
			return errLogin
		} else if err != nil {
			return err
		}
		if err := q.ClearLoginAttempts(ctx, user.ID); err != nil {
			return err
		}
		if err := q.ForgiveLoginAddressAttempt(ctx, address); err != nil {
			return err
		}
		if err := q.DeleteExpiredRefreshTokens(ctx, user.ID); err != nil {
			return err
		}
		if err := q.DeleteExpiredRefreshTokensOfAnyUser(ctx); err != nil {
			return err
		}
		tokens, err = s.issue(ctx, q, user.ID, uuid.Must(uuid.NewV7()))
		return err
	})
	if err != nil {
		return nil, err
	}
	if req.GetRefreshTokenInCookie() {
		if err := s.moveToCookie(ctx, tokens); err != nil {
			return nil, err
		}
	}
	return &pb.LoginResponse{Tokens: tokens}, nil
}

func (s *Service) RefreshToken(ctx context.Context, req *pb.RefreshTokenRequest) (*pb.RefreshTokenResponse, error) {
	token, inCookie, err := chooseRefreshToken(ctx, req.GetRefreshToken())
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errRefresh
	}
	tokens, err := s.rotate(ctx, token)
	if inCookie && errors.Is(err, errRefresh) {
		if err := s.clearCookie(ctx); err != nil {
			return nil, err
		}
	}
	if err != nil {
		return nil, err
	}
	if inCookie {
		if err := s.moveToCookie(ctx, tokens); err != nil {
			return nil, err
		}
	}
	return &pb.RefreshTokenResponse{Tokens: tokens}, nil
}

func (s *Service) rotate(ctx context.Context, token string) (*pb.Tokens, error) {
	hash := auth.HashRefreshToken(token)
	var tokens *pb.Tokens
	reused := false
	err := database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.LockTokenOwner(ctx, hash); errors.Is(err, pgx.ErrNoRows) {
			return errRefresh
		} else if err != nil {
			return err
		}
		found, err := q.LockValidRefreshToken(ctx, hash)
		if errors.Is(err, pgx.ErrNoRows) {
			return errRefresh
		}
		if err != nil {
			return err
		}
		if found.Used {
			reused = true
			return q.DeleteSession(ctx, found.SessionID)
		}
		if err := q.MarkRefreshTokenUsed(ctx, hash); err != nil {
			return err
		}
		if err := q.DeleteExpiredRefreshTokens(ctx, found.UserID); err != nil {
			return err
		}
		tokens, err = s.issue(ctx, q, found.UserID, found.SessionID)
		return err
	})
	if err != nil {
		return nil, err
	}
	if reused {
		return nil, errRefresh
	}
	return tokens, nil
}

func (s *Service) Logout(ctx context.Context, req *pb.LogoutRequest) (*pb.LogoutResponse, error) {
	token, inCookie, err := chooseRefreshToken(ctx, req.GetRefreshToken())
	if err != nil {
		return nil, err
	}
	if token == "" && !inCookie {
		return &pb.LogoutResponse{}, nil
	}
	hash := auth.HashRefreshToken(token)
	err = database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.LockTokenOwner(ctx, hash); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return q.DeleteSessionByToken(ctx, hash)
	})
	if err != nil {
		return nil, err
	}
	if inCookie {
		if err := s.clearCookie(ctx); err != nil {
			return nil, err
		}
	}
	return &pb.LogoutResponse{}, nil
}

func (s *Service) GetMe(ctx context.Context, _ *pb.GetMeRequest) (*pb.GetMeResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	profile, err := Profile(ctx, s.queries, s.view, user.ID)
	if err != nil {
		return nil, err
	}
	listened, err := s.queries.CountListened(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	return &pb.GetMeResponse{Profile: profile, Admin: user.Admin, ListenedCount: listened}, nil
}

func (s *Service) UpdateMe(ctx context.Context, req *pb.UpdateMeRequest) (*pb.UpdateMeResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	if req.DisplayName != nil {
		if *req.DisplayName, err = api.Text("display_name", *req.DisplayName, 1, longestName); err != nil {
			return nil, err
		}
	}
	if req.Bio != nil {
		if *req.Bio, err = api.Text("bio", *req.Bio, 0, longestBio); err != nil {
			return nil, err
		}
	}
	if err := s.queries.UpdateProfile(ctx, db.UpdateProfileParams{ID: user.ID, DisplayName: req.DisplayName, Bio: req.Bio}); err != nil {
		return nil, err
	}
	profile, err := Profile(ctx, s.queries, s.view, user.ID)
	if err != nil {
		return nil, err
	}
	return &pb.UpdateMeResponse{Profile: profile}, nil
}

func (s *Service) ChangePassword(ctx context.Context, req *pb.ChangePasswordRequest) (*pb.ChangePasswordResponse, error) {
	user, err := auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkPassword("new_password", req.GetNewPassword()); err != nil {
		return nil, err
	}
	if err := s.countUserAttempt(ctx, user.ID, passwordChanges); err != nil {
		return nil, err
	}
	hash, err := s.queries.PasswordHash(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	ok, err := auth.VerifyPassword(ctx, hash, req.GetCurrentPassword())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, api.Invalid("current_password", "is wrong")
	}
	newHash, err := auth.HashPassword(ctx, req.GetNewPassword())
	if err != nil {
		return nil, err
	}
	return &pb.ChangePasswordResponse{}, database.InTransaction(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.LockUserWithPassword(ctx, db.LockUserWithPasswordParams{ID: user.ID, PasswordHash: hash}); errors.Is(err, pgx.ErrNoRows) {
			return api.Invalid("current_password", "is wrong")
		} else if err != nil {
			return err
		}
		return setPasswordHash(ctx, q, user.ID, newHash)
	})
}

func (s *Service) issue(ctx context.Context, q *db.Queries, userID, sessionID uuid.UUID) (*pb.Tokens, error) {
	now := time.Now()
	access, accessExpires, err := s.signer.Sign(userID, sessionID, now)
	if err != nil {
		return nil, err
	}
	refresh, refreshExpires := auth.NewRefreshToken(), now.Add(auth.RefreshTokenLifetime)
	if err := q.InsertRefreshToken(ctx, db.InsertRefreshTokenParams{
		TokenHash: auth.HashRefreshToken(refresh), UserID: userID, SessionID: sessionID, ExpiresAt: refreshExpires,
	}); err != nil {
		return nil, err
	}
	return &pb.Tokens{
		AccessToken: access, AccessTokenExpiresAt: timestamppb.New(accessExpires),
		RefreshToken: refresh, RefreshTokenExpiresAt: timestamppb.New(refreshExpires),
	}, nil
}

func Profile(ctx context.Context, q *db.Queries, view store.View, id uuid.UUID) (*pb.Profile, error) {
	user, err := User(ctx, q, view, id)
	return user.GetProfile(), err
}

func setPasswordHash(ctx context.Context, q *db.Queries, id uuid.UUID, hash string) error {
	if err := q.SetPasswordHash(ctx, db.SetPasswordHashParams{ID: id, PasswordHash: hash}); err != nil {
		return err
	}
	if err := q.ClearLoginAttempts(ctx, id); err != nil {
		return err
	}
	if err := q.ClearPasswordChangeAttempts(ctx, id); err != nil {
		return err
	}
	return q.DeleteUserSessions(ctx, id)
}

func checkPassword(field, password string) error {
	if len([]rune(password)) < shortestPassword {
		return api.Invalid(field, "must have at least %d characters", shortestPassword)
	}
	if len([]rune(password)) > longestPassword {
		return api.Invalid(field, "must have at most %d characters", longestPassword)
	}
	return nil
}

func checkUsername(raw string) (string, error) {
	username := strings.ToLower(strings.TrimSpace(raw))
	if !usernames.MatchString(username) {
		return "", api.Invalid("username", "must have 3 to 30 letters, digits, dots, dashes or underscores, and start with a letter or digit")
	}
	return username, nil
}
