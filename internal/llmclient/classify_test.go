package llmclient

import (
	"net/http"
	"testing"
	"time"
)

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		in   string
		want time.Duration
	}{
		{"whole seconds", "3", 3 * time.Second},
		{"fractional seconds", "1.5", 1500 * time.Millisecond},
		{"garbage is ignored", "abc", 0},
		{"negative seconds are ignored", "-1", 0},
		// 按代码: a huge value is capped rather than ignored.
		{"more than a day is capped at 24h", "100000", 24 * time.Hour},
		{"HTTP date 10 seconds ahead", "Wed, 30 Dec 2026 12:00:10 GMT", 10 * time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := parseRetryAfter(c.in, now); got != c.want {
				t.Errorf("parseRetryAfter(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		header http.Header
		want   time.Duration
	}{
		{"Retry-After-Ms wins over Retry-After", http.Header{"Retry-After-Ms": {"500"}, "Retry-After": {"3"}}, 500 * time.Millisecond},
		{"Retry-After alone is used", http.Header{"Retry-After": {"3"}}, 3 * time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := retryAfter(c.header, now); got != c.want {
				t.Errorf("retryAfter(%v) = %v, want %v", c.header, got, c.want)
			}
		})
	}
}

func TestClassifyStatus(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		wantKind string
		wantErr  bool
	}{
		{"401 is an invalid key", 401, "invalid_key", true},
		{"403 is an invalid key", 403, "invalid_key", true},
		{"429 is rate limited", 429, "rate_limited", true},
		{"529 overloaded is rate limited", 529, "rate_limited", true},
		{"400 is a bad request", 400, "bad_request", true},
		{"404 is a bad request", 404, "bad_request", true},
		{"413 is a bad request", 413, "bad_request", true},
		{"302 redirect is an upstream error", 302, "upstream_error", true},
		{"500 is an upstream error", 500, "upstream_error", true},
		{"503 is an upstream error", 503, "upstream_error", true},
		{"200 is not an error", 200, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kind, isErr := classifyStatus(c.status)
			if kind != c.wantKind || isErr != c.wantErr {
				t.Errorf("classifyStatus(%d) = (%q, %v), want (%q, %v)", c.status, kind, isErr, c.wantKind, c.wantErr)
			}
		})
	}
}
