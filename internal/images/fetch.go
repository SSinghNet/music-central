package images

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"syscall"
	"time"
)

const (
	userAgent     = "music-central/0.1 ( https://github.com/SSinghNet/music-central )"
	fetchTimeout  = 25 * time.Second
	dialTimeout   = 5 * time.Second
	defaultPause  = time.Minute
	mostRedirects = 10
	longestPause  = 10 * time.Minute
)

var (
	errPrivateAddress = errors.New("the address is not on the public internet")
	errRedirects      = errors.New("the address redirects too many times or to an address that is not http or https")
	errNoHost         = errors.New("there is no such host")
	errNotHTTPS       = errors.New("the server does not speak https at this address")
	reserved          = prefixes("0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "fec0::/10")
)

type TemporaryError struct {
	Cause error
	Pause time.Duration
}

func (e *TemporaryError) Error() string { return e.Cause.Error() }
func (e *TemporaryError) Unwrap() error { return e.Cause }

type Fetcher struct{ http *http.Client }

func NewFetcher(allowed func(netip.AddrPort) bool) *Fetcher {
	dialer := &net.Dialer{Timeout: dialTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		if to, err := netip.ParseAddrPort(address); err != nil || !allowed(to) {
			return errPrivateAddress
		}
		return nil
	}}
	return &Fetcher{http: &http.Client{Timeout: fetchTimeout, CheckRedirect: checkRedirect, Transport: &http.Transport{
		DialContext: dialer.DialContext, TLSHandshakeTimeout: dialTimeout, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Minute,
	}}}
}

func PublicOnly(to netip.AddrPort) bool {
	address := to.Addr().Unmap()
	if (to.Port() != 80 && to.Port() != 443) || !address.IsGlobalUnicast() || address.IsPrivate() {
		return false
	}
	for _, prefix := range reserved {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

func CheckURL(address string) error {
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
		return errors.New("must be an http or https address")
	}
	return nil
}

func (f *Fetcher) fetch(ctx context.Context, address string) ([]byte, error) {
	if err := CheckURL(address); err != nil {
		return nil, fmt.Errorf("the image address %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "image/jpeg, image/png, image/webp, image/gif")
	resp, err := f.http.Do(req)
	if err != nil {
		return nil, connectionError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp)
	}
	data, err := readLimited(resp.Body, resp.ContentLength)
	if err != nil && !errors.Is(err, ErrTooLarge) {
		return nil, &TemporaryError{Cause: err}
	}
	return data, err
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= mostRedirects || CheckURL(req.URL.String()) != nil {
		return errRedirects
	}
	return nil
}

func connectionError(err error) error {
	for _, permanent := range []error{errPrivateAddress, errRedirects} {
		if errors.Is(err, permanent) {
			return permanent
		}
	}
	var lookup *net.DNSError
	if errors.As(err, &lookup) && lookup.IsNotFound {
		return errNoHost
	}
	var record tls.RecordHeaderError
	if errors.As(err, &record) || errors.Is(err, http.ErrSchemeMismatch) {
		return errNotHTTPS
	}
	return &TemporaryError{Cause: err}
}

func statusError(resp *http.Response) error {
	err := fmt.Errorf("%s returned status %d", resp.Request.URL.Host, resp.StatusCode)
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		seconds = min(max(seconds, 0), int(longestPause/time.Second))
		return &TemporaryError{Cause: err, Pause: cmp.Or(time.Duration(seconds)*time.Second, defaultPause)}
	case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500:
		return &TemporaryError{Cause: err}
	default:
		return err
	}
}

func prefixes(raw ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, prefix := range raw {
		out = append(out, netip.MustParsePrefix(prefix))
	}
	return out
}
