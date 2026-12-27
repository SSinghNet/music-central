package apitest

import (
	"context"
	"encoding/base64"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/auth"
	"github.com/SSinghNet/music-central/internal/database/db"
)

func (a *API) Session(username string) (access, refresh string) {
	a.t.Helper()
	resp := a.Expect(200, "POST", "/v1/auth/login", "", object{"username": username, "password": Password})
	return resp.Text("tokens.access_token"), resp.Text("tokens.refresh_token")
}

func (a *API) Refresh(token string) Response {
	a.t.Helper()
	return a.Call("POST", "/v1/auth/refresh", "", object{"refresh_token": token})
}

func TestLogin(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	before := time.Now()
	resp := api.Expect(200, "POST", "/v1/auth/login", "", object{"username": " AVERY ", "password": Password})
	for field, lifetime := range map[string]time.Duration{"access": auth.AccessTokenLifetime, "refresh": auth.RefreshTokenLifetime} {
		if resp.Text("tokens."+field+"_token") == "" {
			t.Errorf("no %s token", field)
		}
		if off := api.Time(resp.Text("tokens." + field + "_token_expires_at")).Sub(before.Add(lifetime)); off.Abs() > time.Minute {
			t.Errorf("%s token expires %s from what is expected", field, off)
		}
	}

	failures := map[string]string{}
	for name, body := range map[string]object{
		"wrong password":        {"username": "avery", "password": "wrong password"},
		"password in caps":      {"username": "avery", "password": strings.ToUpper(Password)},
		"password with a space": {"username": "avery", "password": Password + " "},
		"password with a null":  {"username": "avery", "password": Password + "\x00"},
		"very long password":    {"username": "avery", "password": strings.Repeat("x", 100_000)},
		"unknown user":          {"username": "nobody", "password": Password},
		"disabled user":         {"username": "robin", "password": Password},
		"null in the username":  {"username": "avery\x00", "password": Password},
		"SQL in the username":   {"username": "' OR 1=1 --", "password": Password},
		"unicode username":      {"username": "ávery", "password": Password},
		"very long username":    {"username": strings.Repeat("a", 100_000), "password": Password},
	} {
		failures[name] = api.ExpectError(unauthenticated, "", "POST", "/v1/auth/login", "", body).Raw
	}
	for name, raw := range failures {
		equal(t, name, raw, failures["wrong password"])
	}

	for _, test := range []struct {
		field string
		body  any
	}{
		{"username", object{}},
		{"username", object{"password": Password}},
		{"username", object{"username": "  ", "password": Password}},
		{"password", object{"username": "avery"}},
		{"password", object{"username": "avery", "password": ""}},
		{"", object{"username": 5, "password": Password}},
		{"", object{"username": object{}, "password": Password}},
		{"username", ""},
	} {
		api.ExpectError(invalidArgument, test.field, "POST", "/v1/auth/login", "", test.body)
	}
}

func TestAccessTokensAreVerified(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	valid := api.Login("avery")
	_, refresh := api.Session("avery")
	now := time.Now()
	claims := func(change func(*jwt.RegisteredClaims)) jwt.RegisteredClaims {
		c := jwt.RegisteredClaims{Issuer: "music-central", Subject: api.User("avery"), IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute))}
		if change != nil {
			change(&c)
		}
		return c
	}
	sign := func(method jwt.SigningMethod, key any, c jwt.RegisteredClaims) string {
		token, err := jwt.NewWithClaims(method, c).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	secret := []byte(Secret)
	parts := strings.Split(valid, ".")
	asAdmin := strings.Split(api.Login("admin"), ".")
	noneHeader := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))

	equal(t, "handmade token", api.Call("GET", "/v1/me", sign(jwt.SigningMethodHS256, secret, claims(nil)), nil).Status, 200)
	for name, token := range map[string]string{
		"expired":           sign(jwt.SigningMethodHS256, secret, claims(func(c *jwt.RegisteredClaims) { c.ExpiresAt = jwt.NewNumericDate(now.Add(-time.Second)) })),
		"without expiry":    sign(jwt.SigningMethodHS256, secret, claims(func(c *jwt.RegisteredClaims) { c.ExpiresAt = nil })),
		"other issuer":      sign(jwt.SigningMethodHS256, secret, claims(func(c *jwt.RegisteredClaims) { c.Issuer = "someone" })),
		"unknown user":      sign(jwt.SigningMethodHS256, secret, claims(func(c *jwt.RegisteredClaims) { c.Subject = absentID })),
		"malformed subject": sign(jwt.SigningMethodHS256, secret, claims(func(c *jwt.RegisteredClaims) { c.Subject = "avery" })),
		"wrong secret":      sign(jwt.SigningMethodHS256, []byte("another-secret-that-is-long-enough"), claims(nil)),
		"other algorithm":   sign(jwt.SigningMethodHS512, secret, claims(nil)),
		"alg none":          sign(jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, claims(nil)),
		"alg none, signed":  noneHeader + "." + parts[1] + "." + parts[2],
		"swapped payload":   parts[0] + "." + asAdmin[1] + "." + parts[2],
		"without signature": parts[0] + "." + parts[1] + ".",
		"cut short":         parts[0] + "." + parts[1],
		"refresh token":     refresh,
	} {
		t.Run(name, func(t *testing.T) {
			api.in(t).ExpectError(unauthenticated, "", "GET", "/v1/me", token, nil)
		})
	}
	for header, want := range map[string]int{
		"Bearer " + valid: 200, "bearer " + valid: 200, "Bearer   " + valid: 200,
		"Bearer é": 401, "Bearer \xff": 401, valid: 401, "Basic " + valid: 401, "Bearer": 401, "Bearer ": 401, "Bearer " + valid + " x": 401,
	} {
		equal(t, "status with "+strings.ReplaceAll(header, valid, "<token>"), api.StatusWithHeader("/v1/me", "Authorization", header), want)
	}
}

func TestRefreshTokensRotate(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, first := api.Session("avery")
	_, other := api.Session("avery")

	second := api.Refresh(first)
	equal(t, "status", second.Status, 200)
	if second.Text("tokens.refresh_token") == first || second.Text("tokens.refresh_token") == "" {
		t.Error("the refresh token did not change")
	}
	equal(t, "username", api.Expect(200, "GET", "/v1/me", second.Text("tokens.access_token"), nil).Text("profile.username"), "avery")
	third := api.Refresh(second.Text("tokens.refresh_token"))
	equal(t, "status", third.Status, 200)

	equal(t, "status of a reused token", api.Refresh(first).Status, 401)
	equal(t, "status of the newest token after reuse", api.Refresh(third.Text("tokens.refresh_token")).Status, 401)
	equal(t, "status of another session", api.Refresh(other).Status, 200)

	api.ExpectError(invalidArgument, "refresh_token", "POST", "/v1/auth/refresh", "", object{})
	for _, token := range []string{"unknown", "\x00", "🎧", strings.ToLower(other), strings.Repeat("x", 100_000)} {
		api.ExpectError(unauthenticated, "", "POST", "/v1/auth/refresh", "", object{"refresh_token": token})
	}
}

func TestExpiredRefreshTokenIsRejected(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	api.Change(func(ctx context.Context, q *db.Queries) error {
		return q.InsertRefreshToken(ctx, db.InsertRefreshTokenParams{
			TokenHash: auth.HashRefreshToken("expired"), UserID: api.Data.Users["avery"], SessionID: uuid.New(), ExpiresAt: time.Now().Add(-time.Second),
		})
	})
	equal(t, "status", api.Refresh("expired").Status, 401)
}

func TestConcurrentRefreshSucceedsOnce(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, refresh := api.Session("avery")
	statuses := make([]int, 8)
	var wait sync.WaitGroup
	for i := range statuses {
		wait.Go(func() { statuses[i] = api.Refresh(refresh).Status })
	}
	wait.Wait()
	succeeded := 0
	for _, status := range statuses {
		if status == 200 {
			succeeded++
		} else if status != 401 {
			t.Errorf("status = %d", status)
		}
	}
	equal(t, "successful refreshes", succeeded, 1)
}

func TestLogout(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, first := api.Session("avery")
	_, other := api.Session("avery")
	second := api.Refresh(first).Text("tokens.refresh_token")
	api.Expect(200, "POST", "/v1/auth/logout", "", object{"refresh_token": second})
	equal(t, "status after logout", api.Refresh(second).Status, 401)
	equal(t, "status of another session", api.Refresh(other).Status, 200)
	api.Expect(200, "POST", "/v1/auth/logout", "", object{"refresh_token": second})
	api.Expect(200, "POST", "/v1/auth/logout", "", object{"refresh_token": "unknown"})
	api.ExpectError(invalidArgument, "refresh_token", "POST", "/v1/auth/logout", "", object{})
}

func TestNoSessionSurvivesARevocationThatRacesWithIt(t *testing.T) {
	t.Parallel()
	for name, revoke := range map[string]func(api *API, admin, user, refresh string) Response{
		"password reset": func(api *API, admin, user, _ string) Response {
			return api.Call("PATCH", "/v1/admin/users/"+user, admin, object{"password": Password})
		},
		"logout": func(api *API, _, _, refresh string) Response {
			return api.Call("POST", "/v1/auth/logout", "", object{"refresh_token": refresh})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := Start(t, nil)
			admin := api.Login("admin")
			for range 25 {
				_, refresh := api.Session("avery")
				var refreshed, revoked Response
				var wait sync.WaitGroup
				wait.Go(func() {
					if name == "password reset" {
						time.Sleep(30 * time.Millisecond)
					}
					for range 40 {
						resp := api.Refresh(refresh)
						if resp.Status != 200 {
							refreshed = resp
							return
						}
						refresh = resp.Text("tokens.refresh_token")
					}
				})
				first := refresh
				wait.Go(func() { revoked = revoke(api, admin, api.User("avery"), first) })
				wait.Wait()
				if revoked.Status != 200 || refreshed.Status != 0 && refreshed.Status != 401 {
					t.Fatalf("revoke = %d, refresh = %d %s", revoked.Status, refreshed.Status, refreshed.Raw)
				}
				if status := api.Refresh(refresh).Status; status != 401 {
					t.Fatalf("a refresh token still works after the %s: %d", name, status)
				}
			}
		})
	}
}

func TestLoginThatRacesWithAPasswordResetLeavesNoSession(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	admin := api.Login("admin")
	path := "/v1/admin/users/" + api.User("avery")
	for round := range 10 {
		old, next := Password, "another password"
		if round%2 == 1 {
			old, next = next, old
		}
		logins := make([]Response, 4)
		var wait sync.WaitGroup
		for i := range logins {
			wait.Go(func() {
				logins[i] = api.Call("POST", "/v1/auth/login", "", object{"username": "avery", "password": old})
			})
		}
		wait.Go(func() {
			if resp := api.Call("PATCH", path, admin, object{"password": next}); resp.Status != 200 {
				t.Errorf("reset = %d", resp.Status)
			}
		})
		wait.Wait()
		for _, login := range logins {
			if login.Status == 200 && api.Refresh(login.Text("tokens.refresh_token")).Status == 200 {
				t.Fatal("a session opened with the old password survived the reset")
			}
		}
	}
}
