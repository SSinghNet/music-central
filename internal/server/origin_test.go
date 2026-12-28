package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAllowOriginAnswersOnlyTheWebApp(t *testing.T) {
	const app = "https://music.example.com"
	failing := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	handler, err := AllowOrigin(app, failing)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, method, origin, asks string
		allowed                    bool
		status                     int
	}{
		{"preflight", http.MethodOptions, app, http.MethodPatch, true, http.StatusNoContent},
		{"error answer", http.MethodGet, app, "", true, http.StatusTeapot},
		{"other site preflight", http.MethodOptions, "https://evil.example", http.MethodPatch, false, http.StatusTeapot},
		{"other site", http.MethodGet, "https://music.example.com.evil.example", "", false, http.StatusTeapot},
		{"plain http", http.MethodGet, "http://music.example.com", "", false, http.StatusTeapot},
		{"no origin", http.MethodGet, "", "", false, http.StatusTeapot},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(test.method, "/v1/me", nil)
			if test.origin != "" {
				r.Header.Set("Origin", test.origin)
			}
			if test.asks != "" {
				r.Header.Set("Access-Control-Request-Method", test.asks)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != test.status {
				t.Errorf("status = %d, want %d", w.Code, test.status)
			}
			want, credentials := "", ""
			if test.allowed {
				want, credentials = app, "true"
			}
			if got := w.Header().Get("Access-Control-Allow-Origin"); got != want {
				t.Errorf("allowed origin = %q, want %q", got, want)
			}
			if got := w.Header().Get("Access-Control-Allow-Credentials"); got != credentials {
				t.Errorf("credentials = %q, want %q", got, credentials)
			}
			if got := w.Header().Get("Vary"); got != "Origin" {
				t.Errorf("Vary = %q", got)
			}
		})
	}
}

func TestAllowOriginRefusesAnythingButOneOrigin(t *testing.T) {
	for _, origin := range []string{"*", "null", "music.example.com", "https://music.example.com/", "https://a.example,https://b.example", "ftp://a.example", "https://user@a.example"} {
		if _, err := AllowOrigin(origin, http.NotFoundHandler()); err == nil {
			t.Errorf("AllowOrigin(%q) was accepted", origin)
		}
	}
}

func TestAllowOriginIsOffByDefault(t *testing.T) {
	handler, err := AllowOrigin("", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Origin", "https://music.example.com")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("allowed origin = %q", got)
	}
}
