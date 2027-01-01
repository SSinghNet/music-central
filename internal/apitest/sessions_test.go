package apitest

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/SSinghNet/music-central/internal/database/databasetest"
)

func (a *API) sessions(token string) []Response {
	a.t.Helper()
	return a.Items("/v1/me/sessions", "sessions", token)
}

func TestSessionsAreListedAndEnded(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	laptop, laptopRefresh := api.Session("avery")
	phone, phoneRefresh := api.Session("avery")
	_, tabletRefresh := api.Session("avery")
	stranger, strangerRefresh := api.Session("blake")

	listed := api.sessions(laptop)
	equal(t, "sessions", len(listed), 3)
	equal(t, "which one is current", []any{listed[0].Get("current"), listed[1].Get("current"), listed[2].Get("current")}, []bool{false, false, true})
	for _, session := range listed {
		created, used := api.Time(session.Text("created_at")), api.Time(session.Text("last_used_at"))
		if time.Since(created).Abs() > time.Minute || used.Sub(created).Abs() > time.Minute {
			t.Errorf("times = %v and %v", created, used)
		}
	}
	mine := listed[2].Text("id")

	refreshed := api.Refresh(laptopRefresh)
	equal(t, "refresh", refreshed.Status, 200)
	laptop, laptopRefresh = refreshed.Text("tokens.access_token"), refreshed.Text("tokens.refresh_token")
	listed = api.sessions(laptop)
	equal(t, "last used", listed[0].Text("id"), mine)
	equal(t, "still current after a refresh", listed[0].Get("current"), true)
	equal(t, "sessions after a refresh", len(listed), 3)
	equal(t, "pages of 1", texts(api.Walk("/v1/me/sessions", "sessions", laptop, 1), "id"), texts(listed, "id"))

	theirs := api.sessions(stranger)[0].Text("id")
	api.ExpectError(notFound, "", "DELETE", "/v1/me/sessions/"+theirs, laptop, nil)
	api.ExpectError(notFound, "", "DELETE", "/v1/me/sessions/"+absentID, laptop, nil)
	phoneID := ""
	for _, session := range api.sessions(phone) {
		if session.Get("current") == true {
			phoneID = session.Text("id")
		}
	}
	api.Expect(200, "DELETE", "/v1/me/sessions/"+phoneID, laptop, nil)
	api.ExpectError(notFound, "", "DELETE", "/v1/me/sessions/"+phoneID, laptop, nil)
	equal(t, "refresh of the ended session", api.Refresh(phoneRefresh).Status, 401)

	equal(t, "others ended", api.Expect(200, "POST", "/v1/me/sessions/end-others", laptop, object{}).Get("ended_count"), 1)
	equal(t, "nothing left to end", api.Expect(200, "POST", "/v1/me/sessions/end-others", laptop, object{}).Get("ended_count"), 0)
	equal(t, "refresh of another session", api.Refresh(tabletRefresh).Status, 401)
	equal(t, "refresh of this session", api.Refresh(laptopRefresh).Status, 200)
	equal(t, "refresh of another user", api.Refresh(strangerRefresh).Status, 200)
	equal(t, "session left", texts(api.sessions(laptop), "id"), []string{mine})
}

func TestTokensWithoutASessionCannotEndTheOthers(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	_, refresh := api.Session("avery")
	claims := jwt.MapClaims{"iss": "music-central", "sub": api.User("avery"), "exp": time.Now().Add(time.Minute).Unix()}
	sign := func() string {
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(Secret))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	old := sign()
	equal(t, "current", api.sessions(old)[0].Get("current"), false)
	api.ExpectError(failedCondition, "", "POST", "/v1/me/sessions/end-others", old, object{})
	equal(t, "refresh", api.Refresh(refresh).Status, 200)
	claims["sid"] = "nope"
	api.ExpectError(unauthenticated, "", "GET", "/v1/me", sign(), nil)
	claims["sid"] = uuid.NewString()
	api.Expect(200, "GET", "/v1/me", sign(), nil)
}

func TestExpiredSessionsAreNotListed(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	token := api.Login("avery")
	databasetest.ExpireRefreshTokens(t, api.Pool)
	equal(t, "sessions", len(api.sessions(token)), 0)
}

func TestSigningInRemovesExpiredTokensOfOthers(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	api.Login("blake")
	databasetest.ExpireRefreshTokens(t, api.Pool)
	databasetest.AddExpiredRefreshTokens(t, api.Pool, 149)
	_, refresh := api.Session("casey")
	equal(t, "tokens after a login", databasetest.Count(t, api.Pool, "refresh_tokens"), 51)
	equal(t, "refresh", api.Refresh(refresh).Status, 200)
	api.Login("avery")
	equal(t, "tokens after another login", databasetest.Count(t, api.Pool, "refresh_tokens"), 3)
}

func TestRefreshRemovesExpiredTokens(t *testing.T) {
	t.Parallel()
	api := Start(t, nil)
	api.Login("avery")
	databasetest.ExpireRefreshTokens(t, api.Pool)
	_, refresh := api.Session("avery")
	equal(t, "tokens after a login", databasetest.Count(t, api.Pool, "refresh_tokens"), 1)
	databasetest.AddExpiredRefreshToken(t, api.Pool)
	equal(t, "refresh", api.Refresh(refresh).Status, 200)
	equal(t, "tokens after a refresh", databasetest.Count(t, api.Pool, "refresh_tokens"), 2)
}
