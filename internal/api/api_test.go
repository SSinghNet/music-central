package api

import "testing"

func TestOnlyWebAddressesAreKept(t *testing.T) {
	for _, address := range []string{"https://example.com", "http://example.com/a?b=c#d", "HTTPS://example.com"} {
		if got := WebURLOrNone(address); got != address {
			t.Errorf("%q became %q", address, got)
		}
	}
	for _, address := range []string{
		"", "javascript:alert(1)", "JavaScript://example.com/%0aalert(1)", "java\nscript:alert(1)", "data:text/html,x",
		"//example.com", "/path", "example.com", "https:", "https:///path", "ftp://example.com",
	} {
		if got := WebURLOrNone(address); got != "" {
			t.Errorf("%q was kept as %q", address, got)
		}
	}
}
