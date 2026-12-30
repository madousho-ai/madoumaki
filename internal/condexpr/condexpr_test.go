package condexpr

import (
	"reflect"
	"testing"
)

var (
	strShape  = Shape{Kind: KindString}
	numShape  = Shape{Kind: KindNumber}
	boolShape = Shape{Kind: KindBool}
	listShape = Shape{Kind: KindList}
)

func participantShape(nullable bool) Shape {
	return Shape{Kind: KindStruct, Nullable: nullable, Fields: map[string]Shape{
		"id": numShape, "name": strShape, "is_bot": boolShape,
	}}
}

// testScope mirrors what the blueprint validator builds: d1 is a Jev decision (answer has no
// "uncertain", prob is a 0–1 unit), d2 is a non-Jev decision, src is a message event source.
var testScope = Scope{
	"d1": {Kind: KindStruct, Fields: map[string]Shape{
		"money": {Kind: KindStruct, Fields: map[string]Shape{
			"answer": {Kind: KindString, Values: []string{"yes", "no"}},
			"prob":   {Kind: KindNumber, Unit: true},
		}},
	}},
	"d2": {Kind: KindStruct, Fields: map[string]Shape{
		"ad": {Kind: KindStruct, Fields: map[string]Shape{
			"answer": {Kind: KindString, Values: []string{"yes", "no", "uncertain"}},
		}},
	}},
	"src": {Kind: KindStruct, Fields: map[string]Shape{
		"message":      {Kind: KindStruct, Fields: map[string]Shape{"text": strShape, "links": listShape}},
		"sender":       participantShape(false),
		"reply_sender": participantShape(true),
	}},
}

func TestCheckClassifiesEachProblem(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantErrs  []Issue
		wantWarns []Issue
	}{
		{
			name:     "string literal outside the allowed answers names the allowed set",
			src:      `d1.money.answer == "yse"`,
			wantErrs: []Issue{{Code: CodeValueNotAllowed, From: 19, To: 24, Param: "yse", Detail: "yes,no"}},
		},
		{
			name:     "uncertain is not an answer of a Jev decision",
			src:      `d1.money.answer == "uncertain"`,
			wantErrs: []Issue{{Code: CodeValueNotAllowed, From: 19, To: 30, Param: "uncertain", Detail: "yes,no"}},
		},
		{
			name:     "unknown root name points at the name",
			src:      `d3.money.prob >= 0.5`,
			wantErrs: []Issue{{Code: CodeUnknownName, From: 0, To: 2, Param: "d3"}},
		},
		{
			name:     "optional chaining is rejected because it errors instead of yielding false",
			src:      `d2?.ad?.answer == "yes"`,
			wantErrs: []Issue{{Code: CodeOptionalChain, From: 0, To: 14}},
		},
		{
			name:     "comparing a participant with a string is a type mismatch",
			src:      `src.sender == "x"`,
			wantErrs: []Issue{{Code: CodeTypeMismatch, From: 11, To: 13}},
		},
		{
			name:     "invalid regex is reported with the regexp error",
			src:      `src.message.text matches "("`,
			wantErrs: []Issue{{Code: CodeRegex, From: 17, To: 24, Detail: "error parsing regexp: missing closing ): `(`"}},
		},
		{
			name:     "a number where a condition needs a bool spans the whole expression",
			src:      `d1.money.prob`,
			wantErrs: []Issue{{Code: CodeNotBool, From: 0, To: 13}},
		},
		{
			name:     "$env cannot bypass the reference check",
			src:      `$env.d1.money.prob > 0.5`,
			wantErrs: []Issue{{Code: CodeUnknownName, From: 0, To: 4, Param: "$env"}},
		},
		{
			name:     "nested predicates are too complex because evaluation cannot be stopped",
			src:      `count([1,2], count([1], # > 0) > 0) > 0`,
			wantErrs: []Issue{{Code: CodeTooComplex, From: 24, To: 29}},
		},
		{
			name:      "a probability compared with a percentage only warns",
			src:       `d1.money.prob >= 50`,
			wantWarns: []Issue{{Code: CodeOutOfRange, From: 17, To: 19}},
		},
		{
			name:      "a field under a nullable participant only warns",
			src:       `src.reply_sender.is_bot`,
			wantWarns: []Issue{{Code: CodeMaybeNil, From: 0, To: 23, Param: "src.reply_sender"}},
		},
		{
			name: "a nil check before the field read silences the nil warning",
			src:  `src.reply_sender != nil and src.reply_sender.is_bot`,
		},
		{
			name:     "offsets are counted in UTF-16 code units",
			src:      `"😀" == src.message.txt`,
			wantErrs: []Issue{{Code: CodeUnknownField, From: 20, To: 23, Param: "txt"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs, warns, _ := Check(tc.src, testScope)
			if !reflect.DeepEqual(errs, tc.wantErrs) {
				t.Errorf("Check(%q) errs = %+v, want %+v", tc.src, errs, tc.wantErrs)
			}
			if !reflect.DeepEqual(warns, tc.wantWarns) {
				t.Errorf("Check(%q) warns = %+v, want %+v", tc.src, warns, tc.wantWarns)
			}
		})
	}
}

func TestEvalResult(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		values  map[string]any
		want    bool
		wantErr *Issue
	}{
		{
			name: "single-level predicate counts matches",
			src:  `count([true,false,true], #) >= 2`,
			want: true,
		},
		{
			name:   "nil guard short-circuits a skipped decision to false",
			src:    `d2 != nil and d2.ad.answer == "yes"`,
			values: map[string]any{"d2": nil},
			want:   false,
		},
		{
			name:    "reading through a nil decision without a guard is a runtime error",
			src:     `d2.ad.answer == "yes"`,
			values:  map[string]any{"d2": nil},
			wantErr: &Issue{Code: CodeOther, From: 3, To: 5, Detail: "cannot fetch ad from <nil>"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, iss := Eval(tc.src, testScope, tc.values)
			if !reflect.DeepEqual(iss, tc.wantErr) {
				t.Errorf("Eval(%q) issue = %+v, want %+v", tc.src, iss, tc.wantErr)
			}
			if res.Value != tc.want {
				t.Errorf("Eval(%q) = %v, want %v", tc.src, res.Value, tc.want)
			}
		})
	}
}

func TestRenderText(t *testing.T) {
	cases := []struct {
		name   string
		tpl    string
		values map[string]any
		want   string
	}{
		{
			name:   "large ids are written in full, not in scientific notation",
			tpl:    `{{ src.sender.id }}`,
			values: map[string]any{"src": map[string]any{"sender": map[string]any{"id": float64(7000000001)}}},
			want:   "7000000001",
		},
		{
			name:   "lists are joined with a comma and a space",
			tpl:    `{{ src.message.links }}`,
			values: map[string]any{"src": map[string]any{"message": map[string]any{"links": []string{"a", "b"}}}},
			want:   "a, b",
		},
		{
			name:   "a missing optional participant renders as empty",
			tpl:    `{{ src.reply_sender.name }}|`,
			values: map[string]any{"src": map[string]any{"reply_sender": nil}},
			want:   "|",
		},
		{
			name: "a string literal can emit the opening delimiter",
			tpl:  `{{ "{{" }}`,
			want: "{{",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, iss := Render(tc.tpl, testScope, tc.values)
			if iss != nil {
				t.Fatalf("Render(%q) issue = %+v, want none", tc.tpl, iss)
			}
			if got.Text != tc.want {
				t.Errorf("Render(%q) = %q, want %q", tc.tpl, got.Text, tc.want)
			}
		})
	}
}

func TestCheckTemplateIssues(t *testing.T) {
	cases := []struct {
		name string
		tpl  string
		want []Issue
	}{
		{
			name: "a whole participant cannot be written into text; offsets are UTF-16",
			tpl:  `😀{{ src.sender }}`,
			want: []Issue{{Code: CodeTplNeedField, From: 5, To: 15, Param: "src.sender"}},
		},
		{
			name: "an unclosed segment spans to the end of the template",
			tpl:  `{{ abc`,
			want: []Issue{{Code: CodeTplUnclosed, From: 0, To: 6}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs, warns := CheckTemplate(tc.tpl, testScope)
			if !reflect.DeepEqual(errs, tc.want) {
				t.Errorf("CheckTemplate(%q) errs = %+v, want %+v", tc.tpl, errs, tc.want)
			}
			if warns != nil {
				t.Errorf("CheckTemplate(%q) warns = %+v, want none", tc.tpl, warns)
			}
		})
	}
}

func TestReservedNames(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"and", true},
		{"count", true},
		{"len", true},
		{"nil", true},
		{"1a", true},
		{"d1", false},
		{"广告", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Reserved(tc.name); got != tc.want {
				t.Errorf("Reserved(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
