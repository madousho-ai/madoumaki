package secrets

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestLast4(t *testing.T) {
	cases := []struct {
		name string
		key  string
		want *string
	}{
		{"long key shows its last four characters", "sk-1234567890", new("7890")},
		{"12 characters is long enough", "sk-123456789", new("6789")},
		{"key shorter than 12 characters shows nothing", "sk-12345678", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got, want := show(Last4(c.key)), show(c.want); got != want {
				t.Errorf("Last4(%q) = %s, want %s", c.key, got, want)
			}
		})
	}
}

func show(p *string) string {
	if p == nil {
		return "nil"
	}
	return `"` + *p + `"`
}

func TestParseKey(t *testing.T) {
	cases := []struct {
		name    string
		raw     []byte
		wantErr string
	}{
		{"31 bytes is too short", []byte(strings.Repeat("k", 31)), "*secrets.KeyLengthError secrets: key must be exactly 32 bytes, got 31 bytes"},
		{"32 bytes is accepted", []byte(strings.Repeat("k", 32)), "<nil> <nil>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseKey(base64.StdEncoding.EncodeToString(c.raw))
			if got := fmt.Sprintf("%T %v", err, err); got != c.wantErr {
				t.Errorf("ParseKey error = %q, want %q", got, c.wantErr)
			}
		})
	}
}

func TestSealOpenOwnerBinding(t *testing.T) {
	key, err := ParseKey(base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	if err != nil {
		t.Fatalf("ParseKey: %v", err)
	}
	sealed := key.Seal("llm_upstream:1", []byte("sk-secret"))
	cases := []struct {
		name    string
		owner   string
		want    string
		wantErr error
	}{
		{"same owner gets the plaintext back", "llm_upstream:1", "sk-secret", nil},
		{"another owner cannot open it", "llm_upstream:2", "", ErrCorrupt},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := key.Open(c.owner, sealed)
			if string(got) != c.want || !errors.Is(err, c.wantErr) {
				t.Errorf("Open(%q) = (%q, %v), want (%q, %v)", c.owner, got, err, c.want, c.wantErr)
			}
		})
	}
}
