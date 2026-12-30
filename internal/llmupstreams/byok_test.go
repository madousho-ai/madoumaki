package llmupstreams

import "testing"

func TestValidProxy(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		wantURL  string
		wantCode string
	}{
		{
			name:    "trims, lowercases scheme and host, keeps userinfo case, drops the root path",
			in:      " SOCKS5://User:secret@P.Example.com:1080/ ",
			wantURL: "socks5://User:secret@p.example.com:1080",
		},
		{"empty means no proxy", "", "", ""},
		{"unsupported scheme is rejected", "ftp://p.example.com:1080", "", "invalid_url"},
		{"missing scheme is rejected", "p.example.com:1080", "", "invalid_url"},
		{"query is rejected", "socks5://p.example.com:1080?x=1", "", "invalid_url"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotURL, gotCode := validProxy(c.in)
			if gotURL != c.wantURL || gotCode != c.wantCode {
				t.Errorf("validProxy(%q) = (%q, %q), want (%q, %q)", c.in, gotURL, gotCode, c.wantURL, c.wantCode)
			}
		})
	}
}
