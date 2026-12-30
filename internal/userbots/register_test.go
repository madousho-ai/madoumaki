package userbots

import "testing"

const thirtyA = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestFindToken(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		wantToken string
		wantOK    bool
	}{
		{"a token inside text is found", "token: 123:" + thirtyA, "123:" + thirtyA, true},
		{"a token followed by more text is cut at the token", "123:" + thirtyA + "-_9 thanks", "123:" + thirtyA + "-_9", true},
		{"29 characters after the colon is not a token", "123:" + thirtyA[:29], "", false},
		{"two different tokens are ambiguous", "123:" + thirtyA + " 456:" + thirtyA, "", false},
		{"the same token twice is ambiguous", "123:" + thirtyA + " 123:" + thirtyA, "", false},
		{"no digits before the colon is not a token", ":" + thirtyA, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := FindToken(c.in)
			if got != c.wantToken || ok != c.wantOK {
				t.Fatalf("FindToken(%q) = %q, %v, want %q, %v", c.in, got, ok, c.wantToken, c.wantOK)
			}
		})
	}
}
