package server

import (
	"fmt"
	"net/http"
	"net/url"
)

const preflightSeconds = "7200"

func AllowOrigin(origin string, next http.Handler) (http.Handler, error) {
	if origin == "" {
		return next, nil
	}
	address, err := url.Parse(origin)
	if err != nil || address.Host == "" || (address.Scheme != "https" && address.Scheme != "http") || origin != address.Scheme+"://"+address.Host {
		return nil, fmt.Errorf("WEB_ORIGIN must be only a scheme and host, such as https://music.example.com, not %q", origin)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := w.Header()
		headers.Add("Vary", "Origin")
		if r.Header.Get("Origin") != origin {
			next.ServeHTTP(w, r)
			return
		}
		headers.Set("Access-Control-Allow-Origin", origin)
		headers.Set("Access-Control-Allow-Credentials", "true")
		if r.Method != http.MethodOptions || r.Header.Get("Access-Control-Request-Method") == "" {
			next.ServeHTTP(w, r)
			return
		}
		headers.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
		headers.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		headers.Set("Access-Control-Max-Age", preflightSeconds)
		w.WriteHeader(http.StatusNoContent)
	}), nil
}
