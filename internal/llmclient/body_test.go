package llmclient

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestNormalizeParams(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		want     string
		wantCode string
	}{
		{"whitespace is compacted but number text is kept", `{ "a": 1.50 }`, `{"a":1.50}`, ""},
		{"empty means no params", "", "{}", ""},
		{"an array is not an object", `[1]`, "", "not_object"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, code := NormalizeParams(c.in)
			if got != c.want || code != c.wantCode {
				t.Errorf("NormalizeParams(%q) = (%q, %q), want (%q, %q)", c.in, got, code, c.want, c.wantCode)
			}
		})
	}
}

func TestProtectedIn(t *testing.T) {
	cases := []struct {
		name     string
		protocol string
		params   string
		want     []string
	}{
		{"OpenAI model and stream are protected", ProtocolOpenAI, `{"model":"x","stream":true,"temperature":0}`, []string{"model", "stream"}},
		{"Anthropic output_config.format is protected", ProtocolAnthropic, `{"output_config":{"format":{},"effort":"high"}}`, []string{"output_config.format"}},
		{"Anthropic output_config.effort is not protected", ProtocolAnthropic, `{"output_config":{"effort":"high"}}`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ProtectedIn(c.protocol, json.RawMessage(c.params)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("ProtectedIn(%s, %s) = %#v, want %#v", c.protocol, c.params, got, c.want)
			}
		})
	}
}
