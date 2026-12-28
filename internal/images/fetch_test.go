package images

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestOnlyPublicAddressesAreAllowed(t *testing.T) {
	for address, want := range map[string]bool{
		"93.184.216.34:443": true, "93.184.216.34:80": true, "[2606:2800:220:1::1]:443": true,
		"93.184.216.34:5432": false, "127.0.0.1:80": false, "10.0.0.1:80": false, "172.16.0.1:443": false, "192.168.1.1:80": false,
		"169.254.169.254:80": false, "100.64.0.1:80": false, "0.0.0.0:80": false, "224.0.0.1:80": false, "255.255.255.255:80": false,
		"[::1]:80": false, "[::ffff:127.0.0.1]:80": false, "[fd00::1]:80": false, "[fe80::1]:80": false, "[64:ff9b::7f00:1]:80": false, "[2002:7f00:1::]:80": false,
	} {
		if got := PublicOnly(netip.MustParseAddrPort(address)); got != want {
			t.Errorf("%s allowed = %v", address, got)
		}
	}
}

func TestFetchRefusesPrivateServersEvenAfterRedirects(t *testing.T) {
	inside := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the private server was reached") }))
	defer inside.Close()
	outside := httptest.NewServer(http.RedirectHandler(inside.URL, http.StatusFound))
	defer outside.Close()
	if _, err := NewFetcher(PublicOnly).fetch(t.Context(), inside.URL); !errors.Is(err, errPrivateAddress) {
		t.Errorf("direct = %v", err)
	}
	only := netip.MustParseAddrPort(outside.Listener.Addr().String())
	if _, err := NewFetcher(func(to netip.AddrPort) bool { return to == only }).fetch(t.Context(), outside.URL); !errors.Is(err, errPrivateAddress) {
		t.Errorf("redirected = %v", err)
	}
	for _, address := range []string{"file:///etc/passwd", "ftp://example.com/a", "https://", "https://user:secret@example.com/a", "a"} {
		if _, err := NewFetcher(PublicOnly).fetch(t.Context(), address); err == nil {
			t.Errorf("%s was fetched", address)
		}
	}
}

func TestFetchTellsOutagesFromMissingImages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			w.WriteHeader(404)
		case "/busy":
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(429)
		case "/busy-for-ages":
			w.Header().Set("Retry-After", "9223372036854775807")
			w.WriteHeader(429)
		case "/broken":
			w.WriteHeader(503)
		case "/large":
			w.Write(make([]byte, MaxBytes+1))
		}
	}))
	defer server.Close()
	fetcher := NewFetcher(func(netip.AddrPort) bool { return true })
	for path, want := range map[string]struct {
		temporary bool
		pause     time.Duration
	}{"/missing": {}, "/large": {}, "/busy": {true, 7 * time.Second}, "/busy-for-ages": {true, longestPause}, "/broken": {true, 0}} {
		_, err := fetcher.fetch(t.Context(), server.URL+path)
		var temporary *TemporaryError
		if err == nil || errors.As(err, &temporary) != want.temporary || (temporary != nil && temporary.Pause != want.pause) {
			t.Errorf("%s = %v", path, err)
		}
	}
}

func TestAddressesThatCannotWorkAreNotTemporary(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := server.URL + "/loop"
		if r.URL.Path == "/scheme" {
			target = "ftp://example.com/a"
		}
		http.Redirect(w, r, target, http.StatusFound)
	}))
	defer server.Close()
	fetcher := NewFetcher(func(netip.AddrPort) bool { return true })
	for address, want := range map[string]error{
		server.URL + "/loop": errRedirects, server.URL + "/scheme": errRedirects, "https://" + server.Listener.Addr().String(): errNotHTTPS,
	} {
		if _, err := fetcher.fetch(t.Context(), address); !errors.Is(err, want) {
			t.Errorf("%s = %v, want %v", address, err, want)
		}
	}
	if err := connectionError(&net.DNSError{IsNotFound: true}); !errors.Is(err, errNoHost) {
		t.Errorf("missing host = %v", err)
	}
}
