package nodes

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExportConfig(t *testing.T) {
	cases := []struct {
		name, kind, in, want string
	}{
		{"a decision drops its LLM upstream and model", "decision",
			`{"llm_upstream":{"kind":"group","id":3},"model":"m","x":1}`, `{"x":1}`},
		{"a decision keeps every other key, sorted", "decision",
			`{"z":"<b>","model":"m","a":2}`, `{"a":2,"z":"<b>"}`},
		{"DM admins clears the selected admins", "dm_admins",
			`{"selected":[1,2]}`, `{"selected":[]}`},
		{"DM admins without a selection gains no selected key", "dm_admins",
			`{"text":"hi"}`, `{"text":"hi"}`},
		{"a kind without an exporter is unchanged", "condition",
			`{"expr":"true","model":"m"}`, `{"expr":"true","model":"m"}`},
		{"an unknown kind is unchanged", "no_such_kind",
			`{"model":"m"}`, `{"model":"m"}`},
		{"a decision config that is not an object is unchanged", "decision",
			`[1]`, `[1]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ExportConfig(c.kind, json.RawMessage(c.in))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Fatalf("ExportConfig(%s, %s) = %s, want %s", c.kind, c.in, got, c.want)
			}
		})
	}
}

func TestIdentProblem(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"letters, digits and underscore are valid", "d_1", ""},
		{"Chinese letters are valid", "广告", ""},
		{"32 characters is the maximum", strings.Repeat("广", 32), ""},
		{"33 characters is too long", strings.Repeat("a", 33), "too_long"},
		{"a leading digit is invalid", "1a", "invalid_chars"},
		{"a hyphen is invalid", "a-b", "invalid_chars"},
		{"a space is invalid", "a b", "invalid_chars"},
		{"invalid UTF-8 is invalid", "a\xff", "invalid_chars"},
		{"empty is required", "", "required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IdentProblem(c.in); got != c.want {
				t.Fatalf("IdentProblem(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestValidNodeDescription(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"plain text with spaces is valid", "删 广告 的节点", ""},
		{"120 characters is the maximum", strings.Repeat("字", 120), ""},
		{"121 characters is too long", strings.Repeat("字", 121), "too_long"},
		{"a newline is invalid", "a\nb", "invalid_chars"},
		{"invalid UTF-8 is invalid", "a\xff", "invalid_chars"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ValidNodeDescription(c.in); got != c.want {
				t.Fatalf("ValidNodeDescription(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestValidNodeDescriptionEmpty(t *testing.T) {
	if got := ValidNodeDescription(""); got != "" {
		t.Fatalf(`ValidNodeDescription("") = %q, want "" (an empty description is allowed)`, got)
	}
}
