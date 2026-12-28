package main

import (
	"strings"
	"testing"
)

func TestThePublicSecretWorksOnlyWithInsecureCookies(t *testing.T) {
	t.Setenv("DATABASE_URL", "not a database")
	for _, test := range []struct {
		secret, insecureCookies string
		refused                 bool
	}{
		{"local-development-only-not-for-deployment", "", true},
		{"local-development-only-not-for-deployment", "true", false},
		{"a-secret-that-only-this-server-knows", "", false},
	} {
		t.Setenv("JWT_SECRET", test.secret)
		t.Setenv("INSECURE_COOKIES", test.insecureCookies)
		if err := run(); err == nil || strings.Contains(err.Error(), "JWT_SECRET") != test.refused {
			t.Errorf("%+v: %v", test, err)
		}
	}
}
