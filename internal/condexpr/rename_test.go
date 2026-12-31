package condexpr_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
)

type renameCase struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Src  string `json:"src"`
	From string `json:"from"`
	To   string `json:"to"`
	Want string `json:"want"`
}

func loadRenameCases(t *testing.T) []renameCase {
	t.Helper()
	raw, err := os.ReadFile("testdata/rename_cases.json")
	if err != nil {
		t.Fatalf("read rename_cases.json: %v", err)
	}
	var cases []renameCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("parse rename_cases.json: %v", err)
	}
	kinds := map[string]int{}
	for _, c := range cases {
		if c.Kind != "expr" && c.Kind != "template" {
			t.Fatalf("case %q has kind %q, want expr or template", c.Name, c.Kind)
		}
		kinds[c.Kind]++
	}
	if kinds["expr"] == 0 || kinds["template"] == 0 {
		t.Fatalf("rename_cases.json has %d expr and %d template cases, want both kinds", kinds["expr"], kinds["template"])
	}
	return cases
}

func TestRenameRefFollowsSharedCaseTable(t *testing.T) {
	for _, c := range loadRenameCases(t) {
		t.Run(c.Name, func(t *testing.T) {
			got, err := condexpr.RenameRef(c.Src, c.From, c.To, c.Kind == "template")
			if err != nil {
				t.Fatalf("RenameRef(%q, %q, %q) error = %v, want none", c.Src, c.From, c.To, err)
			}
			if got != c.Want {
				t.Errorf("RenameRef(%q, %q, %q) = %q, want %q", c.Src, c.From, c.To, got, c.Want)
			}
		})
	}
}

func TestFixedRootNamesAreReserved(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"evt", true},
		{"input", true},
		{"run", true},
		{"src", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := condexpr.Reserved(tc.name); got != tc.want {
				t.Errorf("Reserved(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

var rootScope = condexpr.Scope{
	"evt": {Kind: condexpr.KindStruct, Fields: map[string]condexpr.Shape{
		"message": {Kind: condexpr.KindStruct, Fields: map[string]condexpr.Shape{"text": {Kind: condexpr.KindString}}},
	}},
	"input": {Kind: condexpr.KindStruct, Fields: map[string]condexpr.Shape{"kw": {Kind: condexpr.KindString}}},
	"run":   {Kind: condexpr.KindStruct, Fields: map[string]condexpr.Shape{"at": {Kind: condexpr.KindNumber}}},
}

func TestCheckRootNames(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		wantErrs []condexpr.Issue
	}{
		{name: "evt reads the event", src: `evt.message.text == "x"`},
		{name: "input reads a sub-blueprint input", src: `input.kw == "x"`},
		{name: "run reads the execution", src: `run.at > 0`},
		{
			name:     "src is no longer a root name",
			src:      `src.message.text == "x"`,
			wantErrs: []condexpr.Issue{{Code: "expr_unknown_name", From: 0, To: 3, Param: "src"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs, warns, _ := condexpr.Check(tc.src, rootScope)
			if !reflect.DeepEqual(errs, tc.wantErrs) {
				t.Errorf("Check(%q) errs = %+v, want %+v", tc.src, errs, tc.wantErrs)
			}
			if warns != nil {
				t.Errorf("Check(%q) warns = %+v, want none", tc.src, warns)
			}
		})
	}
}

func TestCheckTemplateRejectsSrcRoot(t *testing.T) {
	errs, _ := condexpr.CheckTemplate(`hi {{ src.message.text }}`, rootScope)
	want := []condexpr.Issue{{Code: "expr_unknown_name", From: 6, To: 9, Param: "src"}}
	if !reflect.DeepEqual(errs, want) {
		t.Errorf("CheckTemplate errs = %+v, want %+v", errs, want)
	}
}

func TestRefOccurrencesKeepsEveryOccurrence(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []condexpr.Occurrence
	}{
		{
			name: "the same reference twice yields two occurrences at their own positions",
			src:  `d2.x && d2.x && evt.d2`,
			want: []condexpr.Occurrence{
				{Root: "d2", Path: "d2.x", From: 0, To: 2},
				{Root: "d2", Path: "d2.x", From: 8, To: 10},
				{Root: "evt", Path: "evt.d2", From: 16, To: 19},
			},
		},
		{
			name: "a string literal equal to a reference name is not an occurrence",
			src:  `d2.answer == "d2" || d20.x`,
			want: []condexpr.Occurrence{
				{Root: "d2", Path: "d2.answer", From: 0, To: 2},
				{Root: "d20", Path: "d20.x", From: 21, To: 24},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := condexpr.RefOccurrences(tc.src)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("RefOccurrences(%q) = %+v, want %+v", tc.src, got, tc.want)
			}
		})
	}
}
