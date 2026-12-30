package account

import (
	"context"
	"testing"

	"google.golang.org/grpc/metadata"
)

func TestClientAddress(t *testing.T) {
	for name, test := range map[string]struct {
		forwarded string
		proxies   int
		want      string
	}{
		"no proxy":                           {"203.0.113.7", 0, "203.0.113.7"},
		"forged without a proxy":             {"198.51.100.1, 203.0.113.7", 0, "203.0.113.7"},
		"one proxy":                          {"203.0.113.7, 172.18.0.5", 1, "203.0.113.7"},
		"forged through a proxy":             {"198.51.100.1, 203.0.113.7, 172.18.0.5", 1, "203.0.113.7"},
		"two proxies":                        {"203.0.113.7, 10.0.0.1, 172.18.0.5", 2, "203.0.113.7"},
		"past the proxy":                     {"127.0.0.1", 1, "127.0.0.1"},
		"one IPv6 network":                   {"2001:db8:1:2:3:4:5:6", 0, "2001:db8:1:2::/64"},
		"IPv4 written as IPv6":               {"::ffff:203.0.113.7", 0, "203.0.113.7"},
		"IPv6 with a zone":                   {"fe80::1%eth0", 0, "fe80::/64"},
		"not an address":                     {"unknown", 0, ""},
		"not an address in front of a proxy": {"unknown, 172.18.0.5", 1, ""},
	} {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-forwarded-for", test.forwarded))
		if got := clientAddress(ctx, test.proxies); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
	if got := clientAddress(context.Background(), 1); got != "" {
		t.Errorf("no header: %q", got)
	}
}
