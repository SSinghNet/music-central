package account

import (
	"context"
	"net/http"

	pb "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/SSinghNet/music-central/internal/auth"
)

const (
	refreshCookie     = "refresh_token"
	refreshCookiePath = "/v1/auth"
)

func chooseRefreshToken(ctx context.Context, fromBody string) (token string, inCookie bool) {
	if fromBody != "" {
		return fromBody, false
	}
	request := http.Request{Header: http.Header{"Cookie": metadata.ValueFromIncomingContext(ctx, "grpcgateway-cookie")}}
	cookie, err := request.Cookie(refreshCookie)
	if err != nil {
		return "", false
	}
	return cookie.Value, true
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
