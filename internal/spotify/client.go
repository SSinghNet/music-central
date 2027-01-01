package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	callTimeout     = 10 * time.Second
	largestResponse = 8 << 20
	recentPlays     = "50"
	defaultPause    = time.Minute
	longestPause    = 24 * time.Hour
)

var (
	scopes = []string{"user-read-currently-playing", "user-read-recently-played"}

	errRejectedGrant = errors.New("Spotify rejected the grant")
	errRejectedToken = errors.New("Spotify rejected the access token")
	errForbidden     = errors.New("Spotify refused the request")
)

type pausedError struct{ until time.Time }

func (e pausedError) Error() string {
	return "Spotify asked for a pause until " + e.until.Format(time.RFC3339)
}

type App struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string
	AccountsURL  string
	APIURL       string
}

func (a App) Check() error {
	redirect, err := url.Parse(a.RedirectURI)
	secure := err == nil && redirect.Host != "" &&
		(redirect.Scheme == "https" || redirect.Scheme == "http" && slices.Contains([]string{"127.0.0.1", "::1"}, redirect.Hostname()))
	switch {
	case a.ClientID == "" || a.ClientSecret == "":
		return errors.New("SPOTIFY_CLIENT_ID and SPOTIFY_CLIENT_SECRET must be set together")
	case !secure:
		return errors.New("SPOTIFY_REDIRECT_URI must be an https address, or http://127.0.0.1 with a port")
	}
	return nil
}

func (a App) authorizeURL(state string) string {
	return a.AccountsURL + "/authorize?" + url.Values{
		"response_type": {"code"}, "client_id": {a.ClientID}, "redirect_uri": {a.RedirectURI},
		"scope": {strings.Join(scopes, " ")}, "state": {state},
	}.Encode()
}

type tokens struct {
	access  string
	refresh string
	expires time.Time
}

type client struct {
	app  App
	http *http.Client

	mu     sync.Mutex
	paused map[string]time.Time
}

func newClient(app App) *client {
	return &client{app: app, http: &http.Client{Timeout: callTimeout}, paused: map[string]time.Time{}}
}

func (c *client) exchange(ctx context.Context, code string) (tokens, error) {
	return c.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {c.app.RedirectURI}})
}

func (c *client) refresh(ctx context.Context, refreshToken string) (tokens, error) {
	fresh, err := c.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
	if err == nil && fresh.refresh == "" {
		fresh.refresh = refreshToken
	}
	return fresh, err
}

func (c *client) token(ctx context.Context, form url.Values) (tokens, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.app.AccountsURL+"/api/token", strings.NewReader(form.Encode()))
	if err != nil {
		return tokens{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(c.app.ClientID), url.QueryEscape(c.app.ClientSecret))
	started := time.Now()
	status, body, err := c.send(req, "token")
	if err != nil {
		return tokens{}, err
	}
	var answer struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Error        string `json:"error"`
	}
	decodeErr := json.Unmarshal(body, &answer)
	if answer.Error == "invalid_grant" {
		return tokens{}, errRejectedGrant
	}
	if status != http.StatusOK {
		return tokens{}, fmt.Errorf("token request returned %d %.40q", status, answer.Error)
	}
	if decodeErr != nil || answer.AccessToken == "" {
		return tokens{}, errors.New("token response is not usable")
	}
	return tokens{access: answer.AccessToken, refresh: answer.RefreshToken, expires: started.Add(time.Duration(answer.ExpiresIn) * time.Second)}, nil
}

func (c *client) get(ctx context.Context, accessToken, path string, query url.Values, into any) (found bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.app.APIURL+path+"?"+query.Encode(), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	status, body, err := c.send(req, path)
	if err != nil {
		return false, err
	}
	switch status {
	case http.StatusOK:
		if json.Unmarshal(body, into) != nil {
			return false, fmt.Errorf("the answer of %s is not usable", path)
		}
		return true, nil
	case http.StatusNoContent:
		return false, nil
	case http.StatusUnauthorized:
		return false, errRejectedToken
	case http.StatusForbidden:
		return false, errForbidden
	default:
		return false, fmt.Errorf("%s returned %d", path, status)
	}
}

func (c *client) send(req *http.Request, endpoint string) (int, []byte, error) {
	c.mu.Lock()
	until := c.paused[endpoint]
	c.mu.Unlock()
	if time.Now().Before(until) {
		return 0, nil, pausedError{until}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		until := time.Now().Add(pauseFor(resp.Header.Get("Retry-After")))
		c.mu.Lock()
		c.paused[endpoint] = until
		c.mu.Unlock()
		return 0, nil, pausedError{until}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, largestResponse))
	return resp.StatusCode, body, err
}

func pauseFor(retryAfter string) time.Duration {
	seconds, err := strconv.Atoi(retryAfter)
	if err != nil || seconds < 1 {
		return defaultPause
	}
	return min(time.Duration(min(seconds, int(longestPause/time.Second)))*time.Second, longestPause)
}
