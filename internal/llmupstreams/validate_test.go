package llmupstreams

import "testing"

func TestNormalizeBaseURL(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		wantURL  string
		wantCode string
	}{
		{"scheme and host are lowercased and the trailing slash dropped", "HTTPS://API.OpenAI.com/v1/", "https://api.openai.com/v1", ""},
		{"userinfo is rejected so a key cannot hide in the URL", "https://user:pw@api.openai.com/v1", "", "invalid_url"},
		{"query is rejected", "https://api.openai.com/v1?key=x", "", "invalid_url"},
		{"non-HTTP scheme is rejected", "ftp://api.openai.com/v1", "", "invalid_url"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotURL, gotCode := normalizeBaseURL(c.in)
			if gotURL != c.wantURL || gotCode != c.wantCode {
				t.Errorf("normalizeBaseURL(%q) = (%q, %q), want (%q, %q)", c.in, gotURL, gotCode, c.wantURL, c.wantCode)
			}
		})
	}
}

func TestSameHost(t *testing.T) {
	cases := []struct {
		name string
		a, b string
		want bool
	}{
		{"explicit default port and a path still match", "https://a.com", "https://a.com:443/v1", true},
		{"http and https on the same host differ", "http://a.com", "https://a.com", false},
		{"http and https on the same explicit port still differ", "http://a.com:443", "https://a.com:443", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sameHost(c.a, c.b); got != c.want {
				t.Errorf("sameHost(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
			}
		})
	}
}
