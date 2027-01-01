package spotify

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnAnswerThatCannotBeReadIsNotRepeatedInTheError(t *testing.T) {
	var answer string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(answer)) }))
	t.Cleanup(server.Close)
	client := newClient(App{APIURL: server.URL})
	for _, answer = range []string{
		`{"items": [{"played_at": "private"}]}`,
		`{"items": [{"track": {"duration_ms": 1234.5}}]}`,
		`{"is_playing": true, "item": {"type": "track", "duration_ms": 1234.5}}`,
		`{"items": [`,
	} {
		_, err := client.plays(t.Context(), "token")
		if err == nil {
			t.Errorf("%s was accepted", answer)
			continue
		}
		if text := err.Error(); !strings.Contains(text, "/v1/me/player/") || strings.Contains(text, "private") || strings.Contains(text, "1234") {
			t.Errorf("err = %v", err)
		}
	}
}
