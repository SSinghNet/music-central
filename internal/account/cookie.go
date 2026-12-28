package account

import (
	"context"
	"mime"
	"net/http"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/auth"
)

const (
	refreshCookie     = "refresh_token"
	refreshCookiePath = "/v1/auth"
)

var errNotJSON = status.Error(codes.InvalidArgument, "the refresh token cookie needs the Content-Type application/json")

func checkJSON(ctx context.Context) error {
	for _, contentType := range metadata.ValueFromIncomingContext(ctx, "grpcgateway-content-type") {
		if mediaType, _, err := mime.ParseMediaType(contentType); err == nil && mediaType == "application/json" {
			return nil
		}
	}
	return errNotJSON
}

func chooseRefreshToken(ctx context.Context, fromBody string) (token string, inCookie bool, err error) {
	if fromBody != "" {
		return fromBody, false, nil
	}
	request := http.Request{Header: http.Header{"Cookie": metadata.ValueFromIncomingContext(ctx, "grpcgateway-cookie")}}
	cookie, err := request.Cookie(refreshCookie)
	if err != nil {
		return "", false, nil
	}
	return cookie.Value, true, checkJSON(ctx)
}

func (s *Service) moveToCookie(ctx context.Context, tokens *pb.Tokens) error {
	token := tokens.GetRefreshToken()
	tokens.RefreshToken = ""
	return s.setCookie(ctx, token, int(auth.RefreshTokenLifetime.Seconds()))
}

func (s *Service) clearCookie(ctx context.Context) error {
	return s.setCookie(ctx, "", -1)
}

func (s *Service) setCookie(ctx context.Context, value string, maxAge int) error {
	cookie := http.Cookie{
		Name: refreshCookie, Value: value, Path: refreshCookiePath, MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: !s.insecureCookies,
	}
	return grpc.SetHeader(ctx, metadata.Pairs("set-cookie", cookie.String()))
}
