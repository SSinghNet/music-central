package server

import (
	"net/http"
	"testing"
)

func TestSlowClientsAreCutOff(t *testing.T) {
	limits := NewHTTP(":0", http.NotFoundHandler())
	if min(limits.ReadHeaderTimeout, limits.ReadTimeout, limits.WriteTimeout, limits.IdleTimeout) <= 0 {
		t.Errorf("a connection can be held forever: %+v", limits)
	}
	if limits.WriteTimeout <= limits.ReadTimeout+longestCall {
		t.Errorf("a slow request can be cut off before its answer: %s", limits.WriteTimeout)
	}
}
