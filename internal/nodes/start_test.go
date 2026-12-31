package nodes

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// parseErrs parses a config that must be rejected and returns its problems.
func parseErrs(t *testing.T, kind, raw string) []gotErr {
	t.Helper()
	k, ok := Get(kind)
	if !ok {
		t.Fatalf("Get(%q) not found", kind)
	}
	c, errs := k.ParseConfig(json.RawMessage(raw))
	if len(errs) == 0 {
		t.Fatalf("ParseConfig(%s, %s) = %+v, want problems", kind, raw, c)
	}
	if c != nil {
		t.Fatalf("ParseConfig(%s, %s) config = %+v, want nil alongside problems", kind, raw, c)
	}
	return flat(errs)
}

type parseCase struct {
	name string
	raw  string
	want []gotErr
}

func runParseErrCases(t *testing.T, kind string, cases []parseCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := parseErrs(t, kind, c.raw); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParseConfig(%s, %s) problems =\n  %+v\nwant\n  %+v", kind, c.raw, got, c.want)
			}
		})
	}
}

// startWith is a message-event start node declaring the given plain inputs.
func startWith(items ...string) string {
	return `{"event":"message","inputs":[` + strings.Join(items, ",") + `]}`
}

func textItem(id, name string) string {
	return fmt.Sprintf(`{"id":%q,"name":%q,"type":"text"}`, id, name)
}

func TestStartParseEvent(t *testing.T) {
	for _, ev := range []string{"message", "member_join", "join_request"} {
		t.Run("event "+ev+" is accepted", func(t *testing.T) {
			got := parseCfg(t, "start", `{"event":"`+ev+`"}`)
			want := &StartConfig{Event: ev, Inputs: []PlainInput{}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("config = %+v, want %+v", got, want)
			}
		})
	}
	runParseErrCases(t, "start", []parseCase{
		// ★ Not taken as the message event: a sub blueprint states which event it takes.
		{"a missing event is required", `{"inputs":[]}`, []gotErr{{Path: "event", Code: "required"}}},
		{"a null event is required", `{"event":null}`, []gotErr{{Path: "event", Code: "required"}}},
		{"an event kind that does not exist is an unknown value", `{"event":"channel_post"}`, []gotErr{{Path: "event", Code: "unknown_value"}}},
		{"a non-string event is an unknown value", `{"event":1}`, []gotErr{{Path: "event", Code: "unknown_value"}}},
		{"an unknown key is an unknown value", `{"event":"message","callee":"x"}`, []gotErr{{Path: "callee", Code: "unknown_value"}}},
		{"a config that is not an object", `[]`, []gotErr{{Path: "", Code: "not_object"}}},
	})
}

func TestStartParseInputsList(t *testing.T) {
	for _, c := range []struct{ name, raw string }{
		{"inputs may be left out", `{"event":"message"}`},
		{"inputs may be null", `{"event":"message","inputs":null}`},
		{"inputs may be empty", `{"event":"message","inputs":[]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := parseCfg(t, "start", c.raw)
			want := &StartConfig{Event: "message", Inputs: []PlainInput{}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("config = %#v, want %#v", got, want)
			}
		})
	}

	items := func(n int) []string {
		var out []string
		for i := range n {
			out = append(out, textItem(fmt.Sprintf("i%d", i), fmt.Sprintf("k%d", i)))
		}
		return out
	}
	t.Run("20 inputs is the maximum", func(t *testing.T) {
		got := parseCfg(t, "start", startWith(items(20)...)).(*StartConfig)
		want := []PlainInput{}
		for i := range 20 {
			want = append(want, PlainInput{ID: fmt.Sprintf("i%d", i), Name: fmt.Sprintf("k%d", i), Type: "text"})
		}
		if !reflect.DeepEqual(got.Inputs, want) {
			t.Fatalf("inputs = %+v, want %+v", got.Inputs, want)
		}
	})
	runParseErrCases(t, "start", []parseCase{
		// ★ The limit and its code are the implementation's; the contract gives none.
		{"21 inputs are too many", startWith(items(21)...), []gotErr{{Path: "inputs", Code: "too_many"}}},
		{"inputs that are not an array are an unknown value", `{"event":"message","inputs":{}}`, []gotErr{{Path: "inputs", Code: "unknown_value"}}},
		{"an input that is not an object", startWith(`"i1"`), []gotErr{{Path: "inputs/0", Code: "not_object"}}},
	})
}

func TestStartParsePlainInput(t *testing.T) {
	raw := startWith(
		`{"id":"i_m","name":"目标","type":"message","required":true,"help":"要查的消息"}`,
		`{"id":"i_p","name":"对象","type":"participant"}`,
		`{"id":"i_kw","name":"关键词","type":"text","default":"价格","help":""}`,
		`{"id":"i_n","name":"次数","type":"number","required":false,"default":3}`,
		`{"id":"i_b","name":"严格","type":"bool","default":false,"help":null}`,
		`{"id":"I-9_z","name":"_x1","type":"text","default":null}`,
	)
	got := parseCfg(t, "start", raw)
	want := &StartConfig{Event: "message", Inputs: []PlainInput{
		{ID: "i_m", Name: "目标", Type: "message", Required: true, Help: "要查的消息"},
		{ID: "i_p", Name: "对象", Type: "participant"},
		{ID: "i_kw", Name: "关键词", Type: "text", Default: json.RawMessage(`"价格"`)},
		{ID: "i_n", Name: "次数", Type: "number", Default: json.RawMessage(`3`)},
		{ID: "i_b", Name: "严格", Type: "bool", Default: json.RawMessage(`false`)},
		{ID: "I-9_z", Name: "_x1", Type: "text"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("config =\n  %+v\nwant\n  %+v", got, want)
	}
}

func TestStartParsePlainInputBoundaries(t *testing.T) {
	ok := []struct{ name, item string }{
		{"a 32-character ID", textItem(strings.Repeat("a", 32), "k")},
		{"a 32-character name", textItem("i1", strings.Repeat("广", 32))},
		{"a 2000-character text default", `{"id":"i1","name":"k","type":"text","default":"` + strings.Repeat("字", 2000) + `"}`},
		{"a 120-character help", `{"id":"i1","name":"k","type":"text","help":"` + strings.Repeat("字", 120) + `"}`},
	}
	for _, c := range ok {
		t.Run(c.name+" is accepted", func(t *testing.T) {
			parseCfg(t, "start", startWith(c.item))
		})
	}
}

func TestStartParsePlainInputProblems(t *testing.T) {
	item := func(fields string) string { return startWith(`{` + fields + `}`) }
	runParseErrCases(t, "start", []parseCase{
		{"a missing ID is required", item(`"name":"k","type":"text"`),
			[]gotErr{{Path: "inputs/0/id", Code: "required"}}},
		{"an ID with a space is invalid", startWith(textItem("i 1", "k")),
			[]gotErr{{Path: "inputs/0/id", Code: "invalid_chars"}}},
		{"an ID with a dot is invalid", startWith(textItem("i.1", "k")),
			[]gotErr{{Path: "inputs/0/id", Code: "invalid_chars"}}},
		{"a Chinese ID is invalid", startWith(textItem("目标", "k")),
			[]gotErr{{Path: "inputs/0/id", Code: "invalid_chars"}}},
		{"a repeated ID is a duplicate on the later input", startWith(textItem("i1", "a"), textItem("i2", "b"), textItem("i1", "c")),
			[]gotErr{{Path: "inputs/2/id", Code: "duplicate"}}},

		{"a missing name is required", item(`"id":"i1","type":"text"`),
			[]gotErr{{Path: "inputs/0/name", Code: "required"}}},
		{"an empty name is required", startWith(textItem("i1", "")),
			[]gotErr{{Path: "inputs/0/name", Code: "required"}}},
		{"a name starting with a digit is invalid", startWith(textItem("i1", "1a")),
			[]gotErr{{Path: "inputs/0/name", Code: "invalid_chars"}}},
		{"a name with a hyphen is invalid", startWith(textItem("i1", "a-b")),
			[]gotErr{{Path: "inputs/0/name", Code: "invalid_chars"}}},
		{"a name with a dot is invalid", startWith(textItem("i1", "a.b")),
			[]gotErr{{Path: "inputs/0/name", Code: "invalid_chars"}}},
		{"a 33-character name is too long", startWith(textItem("i1", strings.Repeat("广", 33))),
			[]gotErr{{Path: "inputs/0/name", Code: "too_long"}}},
		{"a repeated name is a duplicate on the later input", startWith(textItem("i1", "关键词"), textItem("i2", "关键词")),
			[]gotErr{{Path: "inputs/1/name", Code: "duplicate"}}},

		{"a missing type is required", item(`"id":"i1","name":"k"`),
			[]gotErr{{Path: "inputs/0/type", Code: "required"}}},
		{"a type that is not a plain input type is an unknown value", item(`"id":"i1","name":"k","type":"member_join"`),
			[]gotErr{{Path: "inputs/0/type", Code: "unknown_value"}}},
		{"the event type is not a plain input type", item(`"id":"i1","name":"k","type":"event"`),
			[]gotErr{{Path: "inputs/0/type", Code: "unknown_value"}}},

		{"a message input cannot have a default", item(`"id":"i1","name":"k","type":"message","default":"x"`),
			[]gotErr{{Path: "inputs/0/default", Code: "not_applicable"}}},
		{"a participant input cannot have a default", item(`"id":"i1","name":"k","type":"participant","default":1`),
			[]gotErr{{Path: "inputs/0/default", Code: "not_applicable"}}},
		{"a number default for a text input is an unknown value", item(`"id":"i1","name":"k","type":"text","default":1`),
			[]gotErr{{Path: "inputs/0/default", Code: "unknown_value"}}},
		{"a text default for a number input is an unknown value", item(`"id":"i1","name":"k","type":"number","default":"5"`),
			[]gotErr{{Path: "inputs/0/default", Code: "unknown_value"}}},
		{"a number default for a bool input is an unknown value", item(`"id":"i1","name":"k","type":"bool","default":1`),
			[]gotErr{{Path: "inputs/0/default", Code: "unknown_value"}}},
		// ★ The limit is the template limit, which the contract does not tie to defaults.
		{"a 2001-character text default is too long", item(`"id":"i1","name":"k","type":"text","default":"` + strings.Repeat("字", 2001) + `"`),
			[]gotErr{{Path: "inputs/0/default", Code: "too_long"}}},

		{"a 121-character help is too long", item(`"id":"i1","name":"k","type":"text","help":"` + strings.Repeat("字", 121) + `"`),
			[]gotErr{{Path: "inputs/0/help", Code: "too_long"}}},
		{"a help with a newline is invalid", item(`"id":"i1","name":"k","type":"text","help":"a\nb"`),
			[]gotErr{{Path: "inputs/0/help", Code: "invalid_chars"}}},
		{"a non-bool required is an unknown value", item(`"id":"i1","name":"k","type":"text","required":"yes"`),
			[]gotErr{{Path: "inputs/0/required", Code: "unknown_value"}}},
		{"an unknown key on an input is an unknown value", item(`"id":"i1","name":"k","type":"text","label":"x"`),
			[]gotErr{{Path: "inputs/0/label", Code: "unknown_value"}}},

		{"problems of several inputs are all reported in order", startWith(
			`{"id":"i1","name":"1a","type":"text"}`,
			`{"id":"i1","name":"b","type":"message","default":"x"}`),
			[]gotErr{
				{Path: "inputs/0/name", Code: "invalid_chars"},
				{Path: "inputs/1/id", Code: "duplicate"},
				{Path: "inputs/1/default", Code: "not_applicable"},
			}},
	})
}

// A plain input ID follows the graph node ID rule and is reported the same
// way (validate.go graphIDRe): any mismatch is invalid_chars, unlike names,
// which tell too_long and required apart.
func TestStartParsePlainInputIDFormat(t *testing.T) {
	runParseErrCases(t, "start", []parseCase{
		{"a 33-character ID is invalid", startWith(textItem(strings.Repeat("a", 33), "k")),
			[]gotErr{{Path: "inputs/0/id", Code: "invalid_chars"}}},
		{"an empty ID is invalid", startWith(textItem("", "k")),
			[]gotErr{{Path: "inputs/0/id", Code: "invalid_chars"}}},
	})
}

// FR-051: a number is the condition expression's number, with no integer and
// decimal kinds; 5.0 and 5.5 are as good a default as 5.
func TestStartNumberDefaults(t *testing.T) {
	for _, d := range []string{`5`, `5.0`, `5.5`, `-2`} {
		t.Run("default "+d, func(t *testing.T) {
			got := parseCfg(t, "start", startWith(`{"id":"i_n","name":"n","type":"number","default":`+d+`}`)).(*StartConfig)
			// ★ The default is kept as written, not normalised.
			if string(got.Inputs[0].Default) != d {
				t.Fatalf("default = %s, want %s", got.Inputs[0].Default, d)
			}
		})
	}
}

func TestStartBindEnrich(t *testing.T) {
	none := []gotErr{}
	cases := []struct {
		name string
		raw  string
		ctx  ParseContext
		want []gotErr
	}{
		{"images on a member join start node does not apply", `{"event":"member_join","enrich":{"images":true}}`,
			subCtx("member_join"), []gotErr{{Path: "enrich/images", Code: "not_applicable"}}},
		{"images on a join request start node does not apply", `{"event":"join_request","enrich":{"images":true,"references":true}}`,
			subCtx("join_request"), []gotErr{{Path: "enrich/images", Code: "not_applicable"}}},
		{"the start node's own event decides, not the parse context's", `{"event":"member_join","enrich":{"images":true}}`,
			subCtx("message"), []gotErr{{Path: "enrich/images", Code: "not_applicable"}}},
		{"every enrichment on a message start node is fine", `{"event":"message","enrich":{"images":true,"references":true,"public_pages":true,"personal_channel":true}}`,
			subCtx("message"), none},
		{"the other enrichments on a member join start node are fine", `{"event":"member_join","enrich":{"references":true,"public_pages":true,"personal_channel":true}}`,
			subCtx("member_join"), none},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := flat(Bind("start", parseCfg(t, "start", c.raw), c.ctx, nil))
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Bind = %+v, want %+v", got, c.want)
			}
		})
	}
	runParseErrCases(t, "start", []parseCase{
		{"an unknown enrichment is an unknown value", `{"event":"message","enrich":{"bio":true}}`,
			[]gotErr{{Path: "enrich/bio", Code: "unknown_value"}}},
	})
}

func TestStartMarshalJSON(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"no inputs is an empty list, and a message event writes all four enrichments",
			`{"event":"message"}`,
			`{"event":"message","inputs":[],"enrich":{"references":false,"public_pages":false,"images":false,"personal_channel":false}}`},
		{"a member join writes only the enrichments it has",
			`{"event":"member_join","enrich":{"references":true,"personal_channel":true}}`,
			`{"event":"member_join","inputs":[],"enrich":{"references":true,"public_pages":false,"personal_channel":true}}`},
		{"a join request writes only the enrichments it has",
			`{"event":"join_request","enrich":{"public_pages":true}}`,
			`{"event":"join_request","inputs":[],"enrich":{"references":false,"public_pages":true,"personal_channel":false}}`},
		{"required and help are always written, default only when set",
			startWith(
				`{"id":"i_m","name":"目标","type":"message","required":true}`,
				`{"id":"i_kw","name":"关键词","type":"text","default":"<价格&>","help":"要找的词"}`,
				`{"id":"i_n","name":"次数","type":"number","default": 5.0 }`),
			`{"event":"message","inputs":[` +
				`{"id":"i_m","name":"目标","type":"message","required":true,"help":""},` +
				`{"id":"i_kw","name":"关键词","type":"text","required":false,"default":"<价格&>","help":"要找的词"},` +
				`{"id":"i_n","name":"次数","type":"number","required":false,"default":5.0,"help":""}` +
				`],"enrich":{"references":false,"public_pages":false,"images":false,"personal_channel":false}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseCfg(t, "start", c.in).(json.Marshaler).MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Fatalf("MarshalJSON =\n  %s\nwant\n  %s", got, c.want)
			}
			again, err := parseCfg(t, "start", string(got)).(json.Marshaler).MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			if string(again) != c.want {
				t.Fatalf("MarshalJSON after a round trip =\n  %s\nwant\n  %s", again, c.want)
			}
		})
	}
}

func TestStartSignature(t *testing.T) {
	c := parseCfg(t, "start", `{"event":"member_join","inputs":[`+
		`{"id":"i_p","name":"目标","type":"participant","required":true,"help":"要查的人"},`+
		`{"id":"i_n","name":"次数","type":"number","default":5.0},`+
		`{"id":"i_b","name":"严格","type":"bool"}]}`).(*StartConfig)
	got := c.Signature()
	want := Signature{Event: "member_join", Inputs: []PlainInput{
		{ID: "i_p", Name: "目标", Type: "participant", Required: true, Help: "要查的人"},
		{ID: "i_n", Name: "次数", Type: "number", Default: json.RawMessage(`5.0`)},
		{ID: "i_b", Name: "严格", Type: "bool"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Signature() =\n  %+v\nwant\n  %+v", got, want)
	}
	got.Inputs[0].Name = "改了"
	if c.Inputs[0].Name != "目标" {
		t.Fatalf("changing the signature changed the start node: name = %q", c.Inputs[0].Name)
	}
}

func TestStartSignatureWithoutInputs(t *testing.T) {
	got := parseCfg(t, "start", `{"event":"join_request"}`).(*StartConfig).Signature()
	if got.Event != "join_request" || len(got.Inputs) != 0 {
		t.Fatalf("Signature() = %+v, want join_request with no inputs", got)
	}
}

func TestStartKind(t *testing.T) {
	k, _ := Get("start")
	c := parseCfg(t, "start", startWith(textItem("i1", "k")))
	if got, want := k.Ports(c), []Port{{Name: "out", Kind: "exec_out"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Ports = %+v, want %+v", got, want)
	}
	if got := k.RefPrefix(); got != "start" {
		t.Fatalf("RefPrefix = %q, want start", got)
	}
	if info, _ := Info("start"); info.Placement != "sub" || info.Macro {
		t.Fatalf("Info(start) = %+v, want placement sub, not a macro", info)
	}
	res, err := k.Run(t.Context(), nil, c, nil)
	if err != nil || !reflect.DeepEqual(res, Result{Port: "out"}) {
		t.Fatalf("Run = %+v, %v; want {Port: out}, nil", res, err)
	}
}
