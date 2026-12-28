package apitest

import (
	"context"
	"net/http"
	"testing"

	centralv1 "github.com/SSinghNet/music-contracts/gen/go/music/central/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/server"
)

const clearedCookie = "refresh_token=; Path=/v1/auth; Max-Age=0; HttpOnly; Secure; SameSite=Strict"

func (a *API) withCookies(header string) *API {
	copied := *a
	copied.cookie = header
	return copied.sending("application/json; charset=utf-8")
}

func (a *API) sending(contentType string) *API {
	copied := *a
	copied.contentType = contentType
	return &copied
}

func (a *API) withRefreshCookie(token string) *API {
	return a.withCookies("refresh_token=" + token)
}

func (a *API) keptCookie(resp Response) string {
	a.t.Helper()
	cookies := (&http.Response{Header: resp.Header}).Cookies()
	if resp.Status != 200 || len(cookies) != 1 || cookies[0].Value == "" {
		a.t.Fatalf("status = %d with %d cookies, want 200 with a refresh token cookie", resp.Status, len(cookies))
	}
	cookie := cookies[0]
	equal(a.t, "cookie name", cookie.Name, "refresh_token")
	equal(a.t, "cookie path", cookie.Path, "/v1/auth")
	equal(a.t, "cookie domain", cookie.Domain, "")
	equal(a.t, "cookie lifetime", cookie.MaxAge, int(auth.RefreshTokenLifetime.Seconds()))
	equal(a.t, "cookie is hidden from scripts", cookie.HttpOnly, true)
	equal(a.t, "cookie is same-site only", cookie.SameSite == http.SameSiteStrictMode, true)
	equal(a.t, "refresh token in the body", resp.Get("tokens.refresh_token"), "")
	if resp.Text("tokens.access_token") == "" || resp.Text("tokens.refresh_token_expires_at") == "" {
		a.t.Error("the body has no access token or no expiry")
	}
	return cookie.Value
}

func (a *API) loginWithCookie(username string) string {
	a.t.Helper()
	return a.keptCookie(a.sending("application/json").Call("POST", "/v1/auth/login", "", object{"username": username, "password": Password, "refresh_token_in_cookie": true}))
}

func setCookies(resp Response) []string { return resp.Header.Values("Set-Cookie") }

func TestRefreshCookieRotates(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	first := api.loginWithCookie("avery")
	other := api.loginWithCookie("avery")
	refreshed := api.withCookies("theme=dark; refresh_token=" + first + "; x=y").Refresh("")
	second := api.keptCookie(refreshed)
	if second == first {
		t.Error("the refresh token did not change")
	}
	equal(t, "username", api.Expect(200, "GET", "/v1/me", refreshed.Text("tokens.access_token"), nil).Text("profile.username"), "avery")
	third := api.keptCookie(api.withRefreshCookie(second).Call("POST", "/v1/auth/refresh", "", object{}))

	reused := api.withRefreshCookie(first).ExpectError(unauthenticated, "", "POST", "/v1/auth/refresh", "", object{})
	equal(t, "cookies after reuse", setCookies(reused), []string{clearedCookie})
	equal(t, "status of the newest token after reuse", api.withRefreshCookie(third).Refresh("").Status, 401)
	api.keptCookie(api.withRefreshCookie(other).Refresh(""))
}

func TestRefusedRefreshCookieIsCleared(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	refused := api.withRefreshCookie("unknown").ExpectError(unauthenticated, "", "POST", "/v1/auth/refresh", "", object{})
	equal(t, "cookies", setCookies(refused), []string{clearedCookie})
	for _, header := range []string{"", "theme=dark", "refresh_token", "=;;=", "refresh_token=;"} {
		resp := api.withCookies(header).ExpectError(unauthenticated, "", "POST", "/v1/auth/refresh", "", object{})
		equal(t, "message", resp.Text("message"), "refresh token is not valid")
		equal(t, "cookies without a session", len(setCookies(resp)), 0)
	}
	token := api.loginWithCookie("avery")
	wrong := api.withRefreshCookie(token).Call("POST", "/v1/auth/login", "", object{"username": "avery", "password": "wrong password", "refresh_token_in_cookie": true})
	equal(t, "status of a failed login", wrong.Status, 401)
	equal(t, "cookies of a failed login", len(setCookies(wrong)), 0)
	api.keptCookie(api.withRefreshCookie(token).Refresh(""))
}

func TestTokenInTheBodyIgnoresTheCookie(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	cookie := api.loginWithCookie("avery")
	browser := api.withRefreshCookie(cookie)
	login := browser.Expect(200, "POST", "/v1/auth/login", "", object{"username": "blake", "password": Password})
	equal(t, "cookies after login", len(setCookies(login)), 0)
	refreshed := browser.Refresh(login.Text("tokens.refresh_token"))
	equal(t, "status", refreshed.Status, 200)
	equal(t, "cookies after refresh", len(setCookies(refreshed)), 0)
	equal(t, "username", api.Expect(200, "GET", "/v1/me", refreshed.Text("tokens.access_token"), nil).Text("profile.username"), "blake")
	token := refreshed.Text("tokens.refresh_token")
	if token == "" {
		t.Error("the body has no refresh token")
	}
	refused := browser.Refresh("unknown")
	equal(t, "status of a refused token", refused.Status, 401)
	equal(t, "cookies after a refused token", len(setCookies(refused)), 0)
	logout := browser.Expect(200, "POST", "/v1/auth/logout", "", object{"refresh_token": token})
	equal(t, "cookies after logout", len(setCookies(logout)), 0)
	equal(t, "status after logout", api.Refresh(token).Status, 401)
	api.keptCookie(browser.Refresh(""))
}

func TestLogoutWithTheCookie(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token, other := api.loginWithCookie("avery"), api.loginWithCookie("avery")
	equal(t, "cookies without a session", len(setCookies(api.Expect(200, "POST", "/v1/auth/logout", "", object{}))), 0)
	for range 2 {
		equal(t, "cookies", setCookies(api.withRefreshCookie(token).Expect(200, "POST", "/v1/auth/logout", "", object{})), []string{clearedCookie})
	}
	equal(t, "status after logout", api.withRefreshCookie(token).Refresh("").Status, 401)
	api.keptCookie(api.withRefreshCookie(other).Refresh(""))
}

func TestRefreshCookieIsSecureUnlessTurnedOff(t *testing.T) {
	t.Parallel()
	for _, insecure := range []bool{false, true} {
		api := StartWith(t, server.Dependencies{InsecureCookies: insecure})
		resp := api.sending("application/json").Expect(200, "POST", "/v1/auth/login", "", object{"username": "avery", "password": Password, "refresh_token_in_cookie": true})
		api.keptCookie(resp)
		equal(t, "secure", (&http.Response{Header: resp.Header}).Cookies()[0].Secure, !insecure)
	}
}

func TestOtherGRPCHeadersKeepTheirPrefix(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	equal(t, "content type", api.Expect(200, "GET", "/v1/releases", "", nil).Header.Get("Grpc-Metadata-Content-Type"), "application/grpc")
}

func TestRefreshCookieOverPlainGRPC(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	client := centralv1.NewAccountServiceClient(api.Conn)
	_, err := client.Login(t.Context(), &centralv1.LoginRequest{Username: "avery", Password: Password, RefreshTokenInCookie: true})
	equal(t, "login that asks for a cookie", status.Code(err), codes.InvalidArgument)
	login, err := client.Login(t.Context(), &centralv1.LoginRequest{Username: "avery", Password: Password})
	if err != nil || login.GetTokens().GetRefreshToken() == "" {
		t.Errorf("login = %v with a token: %v", err, login.GetTokens().GetRefreshToken() != "")
	}
	refresh := func(ctx context.Context) codes.Code {
		_, err := client.RefreshToken(ctx, &centralv1.RefreshTokenRequest{})
		return status.Code(err)
	}
	equal(t, "without metadata", refresh(t.Context()), codes.Unauthenticated)
	for _, value := range []string{"", "=;;=", "refresh_token=unknown", "refresh_token=\"; Path=/"} {
		ctx := metadata.AppendToOutgoingContext(t.Context(), "grpcgateway-cookie", value, "grpcgateway-cookie", "refresh_token=other", "grpcgateway-content-type", "application/json")
		equal(t, "with made-up metadata", refresh(ctx), codes.Unauthenticated)
	}
}

func TestRefreshCookieNeedsJSON(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.loginWithCookie("avery")
	login := object{"username": "avery", "password": Password, "refresh_token_in_cookie": true}
	for _, contentType := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x", "text/plain; x=application/json", "nonsense;;"} {
		browser := api.withRefreshCookie(token).sending(contentType)
		for path, body := range map[string]object{"login": login, "refresh": {}, "logout": {}} {
			refused := browser.ExpectError(invalidArgument, "", "POST", "/v1/auth/"+path, "", body)
			equal(t, "cookies of "+path+" as "+contentType, len(setCookies(refused)), 0)
		}
		withoutCookie := api.sending(contentType)
		inBody := withoutCookie.Expect(200, "POST", "/v1/auth/login", "", object{"username": "avery", "password": Password}).Text("tokens.refresh_token")
		refreshed := browser.Refresh(inBody)
		equal(t, "status of a token in the body as "+contentType, refreshed.Status, 200)
		browser.Expect(200, "POST", "/v1/auth/logout", "", object{"refresh_token": refreshed.Text("tokens.refresh_token")})
		equal(t, "status without any token as "+contentType, withoutCookie.Refresh("").Status, 401)
	}
	api.keptCookie(api.withRefreshCookie(token).Refresh(""))
}
