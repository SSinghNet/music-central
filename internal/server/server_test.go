package server

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/SSinghNet/music-central/internal/auth"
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

func TestEveryRegisteredMethodHasAnAccessRule(t *testing.T) {
	signer, err := auth.NewSigner("a-secret-that-is-only-used-by-tests")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewGRPC(Dependencies{Signer: signer})
	if err != nil {
		t.Fatal(err)
	}
	rules := auth.ContractAccess()
	var without []string
	for service, info := range srv.GetServiceInfo() {
		for _, method := range info.Methods {
			name := "/" + service + "/" + method.Name
			if _, found := rules[name]; !found {
				without = append(without, name)
			}
			delete(rules, name)
		}
	}
	slices.Sort(without)
	if want := []string{
		"/grpc.health.v1.Health/Check", "/grpc.health.v1.Health/List", "/grpc.health.v1.Health/Watch",
		"/grpc.reflection.v1.ServerReflection/ServerReflectionInfo", "/grpc.reflection.v1alpha.ServerReflection/ServerReflectionInfo",
	}; !slices.Equal(without, want) {
		t.Errorf("methods without a rule = %q, want %q", without, want)
	}
	if len(rules) > 0 {
		t.Errorf("rules for methods that are not registered: %q", slices.Sorted(maps.Keys(rules)))
	}
}
