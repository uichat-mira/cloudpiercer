package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProxyPublicHost(t *testing.T) {
	const host = "cloudpiercer.example.com"
	if err := validatePublicHost(host); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"", "127.0.0.1", "https://example.com", "example.com:443", "foo..example.com"} {
		if validatePublicHost(h) == nil {
			t.Fatalf("invalid host accepted: %q", h)
		}
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := publicHostHandler(host, next)
	for _, tt := range []struct {
		host string
		want int
	}{{host, 204}, {host + ":443", 204}, {"evil.example", 403}, {"127.0.0.1:18444", 403}, {host + ":8443", 403}} {
		req := httptest.NewRequest("POST", "http://127.0.0.1/mcp", nil)
		req.Host = tt.host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tt.want {
			t.Fatalf("host %q: %d", tt.host, rec.Code)
		}
	}
}
