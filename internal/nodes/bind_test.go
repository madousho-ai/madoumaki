package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
)

// gotErr is a FieldError with its span flattened, so a case can write the
// whole expected problem as one literal.
type gotErr struct {
	Path, Code, Param, Span string
}

func flat(errs []FieldError) []gotErr {
	out := []gotErr{}
	for _, e := range errs {
		g := gotErr{Path: e.Path, Code: e.Code, Param: e.Param}
		if e.From != nil || e.To != nil {
			g.Span = fmt.Sprintf("%d-%d", deref0(e.From), deref0(e.To))
		}
		out = append(out, g)
	}
	return out
}

func deref0(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

func parseCfg(t *testing.T, kind, raw string) Config {
	t.Helper()
	k, ok := Get(kind)
	if !ok {
		t.Fatalf("Get(%q) not found", kind)
	}
	c, errs := k.ParseConfig(json.RawMessage(raw))
	if len(errs) > 0 {
		t.Fatalf("ParseConfig(%s, %s) = %+v, want no problems", kind, raw, errs)
	}
	return c
}

func ref(path string) Input { return Input{Ref: path} }

func cnst(raw string) Input { return Input{Const: json.RawMessage(raw)} }

const decisionCfg = `{"llm_upstream":{"kind":"group","id":1},"model":{"model_id":"m"},"blocks":%s,"questions":[{"name":"q","type":"yes_no","instructions":"是广告吗"}]}`

func decisionWith(blocks string) string { return fmt.Sprintf(decisionCfg, blocks) }

const sendCfg = `{"text":%q,"mention_admins":false,"mentions":[],"delete_after":0}`

// constKind stands in for a node kind with text, number and bool data
// inputs: no real kind has one yet (only the unwritten call_blueprint will),
// but Bind and ReadInputs already check and read constants for them.
type constKind struct{}

const kindConstTest = "test_const"

func (constKind) Name() string      { return kindConstTest }
func (constKind) RefPrefix() string { return "t" }
func (constKind) ParseConfig(json.RawMessage) (Config, []FieldError) {
	return struct{}{}, nil
}
func (constKind) Bind(Config, ParseContext) []FieldError { return nil }
func (constKind) Ports(Config) []Port {
	return []Port{
		{Name: PortIn, Kind: PortExecIn, Required: true},
		{Name: "kw", Kind: PortDataIn, Type: TypeText},
		{Name: "n", Kind: PortDataIn, Type: TypeNumber},
		{Name: "b", Kind: PortDataIn, Type: TypeBool},
	}
}
func (constKind) AcceptsNil() bool                            { return false }
func (constKind) Shape(Config, string) (condexpr.Shape, bool) { return condexpr.Shape{}, false }
func (constKind) Warnings(context.Context, Checker, int64, Config) []Warning {
	return nil
}
func (constKind) Run(context.Context, Env, Config, map[string]Value) (Result, error) {
	return Result{}, nil
}

func withConstKind(t *testing.T) {
	t.Helper()
	saved := table
	table = append(append([]KindInfo(nil), table...), KindInfo{Name: kindConstTest, Placement: PlacementBoth, impl: constKind{}})
	t.Cleanup(func() { table = saved })
}

type bindCase struct {
	name   string
	kind   string
	cfg    string
	ctx    ParseContext
	inputs map[string]Input
	want   []gotErr
}

func runBindCases(t *testing.T, cases []bindCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := flat(Bind(c.kind, parseCfg(t, c.kind, c.cfg), c.ctx, c.inputs))
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Bind(%s, %+v, %+v) =\n  %+v\nwant\n  %+v", c.kind, c.ctx, c.inputs, got, c.want)
			}
		})
	}
}

func TestBindDataInputs(t *testing.T) {
	withConstKind(t)
	msg, join, req := mainCtx("message"), mainCtx("member_join"), mainCtx("join_request")
	sub := subCtx("message", subInputs...)
	none := []gotErr{}
	runBindCases(t, []bindCase{
		{"a required input left out is required", "ban", `{}`, msg, nil,
			[]gotErr{{Path: "inputs/participant", Code: "required"}}},
		{"the decision's material left out is required", "decision", decisionWith(`["message"]`), msg, nil,
			[]gotErr{{Path: "inputs/material", Code: "required"}}},
		{"an input with neither ref nor const is an unknown value", "ban", `{}`, msg,
			map[string]Input{"participant": {}},
			[]gotErr{{Path: "inputs/participant", Code: "unknown_value"}}},
		{"an input with both ref and const is an unknown value", "kick", `{}`, msg,
			map[string]Input{"participant": {Ref: "evt.sender", Const: json.RawMessage(`"x"`)}},
			[]gotErr{{Path: "inputs/participant", Code: "unknown_value"}}},
		{"a constant for a participant input does not apply", "ban", `{}`, msg,
			map[string]Input{"participant": cnst(`123`)},
			[]gotErr{{Path: "inputs/participant", Code: "not_applicable"}}},
		{"a constant for a message input does not apply", "delete_message", `{}`, msg,
			map[string]Input{"message": cnst(`"hi"`)},
			[]gotErr{{Path: "inputs/message", Code: "not_applicable"}}},
		{"a constant for the decision's material does not apply", "decision", decisionWith(`["message"]`), msg,
			map[string]Input{"material": cnst(`"hi"`)},
			[]gotErr{{Path: "inputs/material", Code: "not_applicable"}}},
		{"a number constant for a text input is an unknown value", kindConstTest, `{}`, msg,
			map[string]Input{"kw": cnst(`1`)},
			[]gotErr{{Path: "inputs/kw", Code: "unknown_value"}}},
		{"a text constant for a number input is an unknown value", kindConstTest, `{}`, msg,
			map[string]Input{"n": cnst(`"3"`)},
			[]gotErr{{Path: "inputs/n", Code: "unknown_value"}}},
		{"a number constant for a bool input is an unknown value", kindConstTest, `{}`, msg,
			map[string]Input{"b": cnst(`1`)},
			[]gotErr{{Path: "inputs/b", Code: "unknown_value"}}},
		{"constants of the right type are fine", kindConstTest, `{}`, msg,
			map[string]Input{"kw": cnst(`"价格"`), "n": cnst(`2.5`), "b": cnst(`false`)},
			none},

		{"G4: a participant input given evt.message is a type mismatch", "ban", `{}`, msg,
			map[string]Input{"participant": ref("evt.message")},
			[]gotErr{{Path: "inputs/participant", Code: "ref_type", Param: "evt.message"}}},
		{"a message input given evt.sender is a type mismatch", "delete_message", `{}`, msg,
			map[string]Input{"message": ref("evt.sender")},
			[]gotErr{{Path: "inputs/message", Code: "ref_type", Param: "evt.sender"}}},
		{"a join request input given evt.applicant is a type mismatch", "approve_join_request", `{}`, req,
			map[string]Input{"join_request": ref("evt.applicant")},
			[]gotErr{{Path: "inputs/join_request", Code: "ref_type", Param: "evt.applicant"}}},
		{"the decision's material given evt.sender is a type mismatch", "decision", decisionWith(`["message"]`), msg,
			map[string]Input{"material": ref("evt.sender")},
			[]gotErr{{Path: "inputs/material", Code: "ref_type", Param: "evt.sender"}}},
		{"a participant input given a message plain input is a type mismatch", "mute", `{"seconds":60}`, sub,
			map[string]Input{"participant": ref("input.目标消息")},
			[]gotErr{{Path: "inputs/participant", Code: "ref_type", Param: "input.目标消息"}}},

		{"G5: evt.member on a message event is unknown", "ban", `{}`, msg,
			map[string]Input{"participant": ref("evt.member")},
			[]gotErr{{Path: "inputs/participant", Code: "ref_unknown", Param: "evt.member"}}},
		{"evt.sender on a member join is unknown", "kick", `{}`, join,
			map[string]Input{"participant": ref("evt.sender")},
			[]gotErr{{Path: "inputs/participant", Code: "ref_unknown", Param: "evt.sender"}}},
		{"a field path is not a reference path", "delete_message", `{}`, msg,
			map[string]Input{"message": ref("evt.message.text")},
			[]gotErr{{Path: "inputs/message", Code: "ref_unknown", Param: "evt.message.text"}}},
		{"an undeclared plain input in a sub blueprint is unknown", "ban", `{}`, sub,
			map[string]Input{"participant": ref("input.未声明")},
			[]gotErr{{Path: "inputs/participant", Code: "ref_unknown", Param: "input.未声明"}}},
		{"G6: input.x in the main blueprint is outside a sub blueprint", "ban", `{}`, msg,
			map[string]Input{"participant": ref("input.x")},
			[]gotErr{{Path: "inputs/participant", Code: "input_outside_sub", Param: "input.x"}}},

		{"names that are not data inputs are unknown values, sorted", "ban", `{}`, msg,
			map[string]Input{"participant": ref("evt.sender"), "zz": ref("evt"), "message": ref("evt.message")},
			[]gotErr{{Path: "inputs/message", Code: "unknown_value"}, {Path: "inputs/zz", Code: "unknown_value"}}},
		{"a kind without data inputs takes no inputs", "add_labels", `{"labels":["spam"]}`, msg,
			map[string]Input{"subject": ref("evt")},
			[]gotErr{{Path: "inputs/subject", Code: "unknown_value"}}},
		{"an input of the execution port's name is not a data input", "ban", `{}`, msg,
			map[string]Input{"participant": ref("evt.sender"), "in": ref("evt")},
			[]gotErr{{Path: "inputs/in", Code: "unknown_value"}}},
		{"every input is checked: missing, wrong type and extra together", "send_message", fmt.Sprintf(sendCfg, "hi"), msg,
			map[string]Input{"@mention": ref("evt.message"), "@reply": ref("evt.sender"), "x": cnst(`1`)},
			[]gotErr{
				{Path: "inputs/@mention", Code: "ref_type", Param: "evt.message"},
				{Path: "inputs/@reply", Code: "ref_type", Param: "evt.sender"},
				{Path: "inputs/x", Code: "unknown_value"},
			}},
	})
}

func TestBindDataInputsClean(t *testing.T) {
	msg, join, req := mainCtx("message"), mainCtx("member_join"), mainCtx("join_request")
	sub := subCtx("message", subInputs...)
	none := []gotErr{}
	runBindCases(t, []bindCase{
		{"ban takes evt.sender on a message event", "ban", `{}`, msg,
			map[string]Input{"participant": ref("evt.sender")}, none},
		{"ban takes evt.reply_sender on a message event", "ban", `{}`, msg,
			map[string]Input{"participant": ref("evt.reply_sender")}, none},
		{"kick takes evt.member on a member join", "kick", `{}`, join,
			map[string]Input{"participant": ref("evt.member")}, none},
		{"mute takes evt.inviter on a member join", "mute", `{"seconds":60}`, join,
			map[string]Input{"participant": ref("evt.inviter")}, none},
		{"ban takes evt.applicant on a join request", "ban", `{}`, req,
			map[string]Input{"participant": ref("evt.applicant")}, none},
		{"delete_message takes evt.message", "delete_message", `{}`, msg,
			map[string]Input{"message": ref("evt.message")}, none},
		{"delete_message takes bare evt on a message event", "delete_message", `{}`, msg,
			map[string]Input{"message": ref("evt")}, none},
		{"approve takes evt.join_request", "approve_join_request", `{}`, req,
			map[string]Input{"join_request": ref("evt.join_request")}, none},
		{"decline takes bare evt on a join request", "decline_join_request", `{}`, req,
			map[string]Input{"join_request": ref("evt")}, none},
		{"the decision's material takes evt.message", "decision", decisionWith(`["message","sender"]`), msg,
			map[string]Input{"material": ref("evt.message")}, none},
		{"the decision's material takes evt.reply_message", "decision", decisionWith(`["message"]`), msg,
			map[string]Input{"material": ref("evt.reply_message")}, none},
		{"the decision's material takes evt.member_join", "decision", decisionWith(`["member","join"]`), join,
			map[string]Input{"material": ref("evt.member_join")}, none},
		{"the decision's material takes evt.join_request", "decision", decisionWith(`["member","join_request"]`), req,
			map[string]Input{"material": ref("evt.join_request")}, none},
		{"ban takes a participant plain input in a sub blueprint", "ban", `{}`, sub,
			map[string]Input{"participant": ref("input.目标")}, none},
		{"delete_message takes a message plain input in a sub blueprint", "delete_message", `{}`, sub,
			map[string]Input{"message": ref("input.目标消息")}, none},
		{"send_message has only optional inputs", "send_message", fmt.Sprintf(sendCfg, "hi"), msg, nil, none},
		{"send_message takes evt.reply_sender and evt.reply_message", "send_message", fmt.Sprintf(sendCfg, "hi"), msg,
			map[string]Input{"@mention": ref("evt.reply_sender"), "@reply": ref("evt.reply_message")}, none},
		{"dm_admins about takes evt.member_join", "dm_admins", `{"to":"owner","selected":[],"text":"hi"}`, join,
			map[string]Input{"@about": ref("evt.member_join")}, none},
		{"record_sink without a subject is fine", "record_sink", `{"image_storage":"metadata"}`, msg, nil, none},
	})
}

func TestBindRecordSubject(t *testing.T) {
	msg, join, req := mainCtx("message"), mainCtx("member_join"), mainCtx("join_request")
	none := []gotErr{}
	const cfg = `{"image_storage":"metadata"}`
	subj := func(path string) map[string]Input { return map[string]Input{"subject": ref(path)} }
	runBindCases(t, []bindCase{
		{"evt on a message event", "record_sink", cfg, msg, subj("evt"), none},
		{"evt.message on a message event", "record_sink", cfg, msg, subj("evt.message"), none},
		{"evt.reply_message on a message event", "record_sink", cfg, msg, subj("evt.reply_message"), none},
		{"evt on a member join", "record_sink", cfg, join, subj("evt"), none},
		{"evt on a join request", "record_sink", cfg, req, subj("evt"), none},
		{"evt.reply_message in a sub blueprint on a message event", "record_sink", cfg, subCtx("message", subInputs...), subj("evt.reply_message"), none},

		{"evt.sender is not a subject", "record_sink", cfg, msg, subj("evt.sender"),
			[]gotErr{{Path: "inputs/subject", Code: "record_subject", Param: "evt.sender"}}},
		{"evt.reply_sender is not a subject", "record_sink", cfg, msg, subj("evt.reply_sender"),
			[]gotErr{{Path: "inputs/subject", Code: "record_subject", Param: "evt.reply_sender"}}},
		{"G8: a message plain input is not a subject", "record_sink", cfg, subCtx("message", subInputs...), subj("input.目标消息"),
			[]gotErr{{Path: "inputs/subject", Code: "record_subject", Param: "input.目标消息"}}},
		{"G9: evt.reply_message on a member join is not a subject", "record_sink", cfg, join, subj("evt.reply_message"),
			[]gotErr{{Path: "inputs/subject", Code: "record_subject", Param: "evt.reply_message"}}},
		{"evt.message on a member join is not a subject", "record_sink", cfg, join, subj("evt.message"),
			[]gotErr{{Path: "inputs/subject", Code: "record_subject", Param: "evt.message"}}},
		{"evt.member_join is not a subject: only evt, evt.message and evt.reply_message are", "record_sink", cfg, join, subj("evt.member_join"),
			[]gotErr{{Path: "inputs/subject", Code: "record_subject", Param: "evt.member_join"}}},
		{"evt.join_request is not a subject", "record_sink", cfg, req, subj("evt.join_request"),
			[]gotErr{{Path: "inputs/subject", Code: "record_subject", Param: "evt.join_request"}}},
		{"a constant subject does not apply", "record_sink", cfg, msg, map[string]Input{"subject": cnst(`"evt"`)},
			[]gotErr{{Path: "inputs/subject", Code: "not_applicable"}}},
	})
}

func TestBindExpressionRoots(t *testing.T) {
	msg := mainCtx("message")
	sub := subCtx("message", subInputs...)
	none := []gotErr{}
	cond := func(expr string) string { b, _ := json.Marshal(map[string]string{"expr": expr}); return string(b) }
	runBindCases(t, []bindCase{
		{"evt.member on a message event is unknown, spanning root and property", "condition",
			cond(`true && evt.member.is_bot`), msg, nil,
			[]gotErr{{Path: "expr", Code: "ref_unknown", Param: "evt.member", Span: "8-18"}}},
		{"evt.sender on a join request is unknown", "condition",
			cond(`evt.sender.is_bot`), mainCtx("join_request"), nil,
			[]gotErr{{Path: "expr", Code: "ref_unknown", Param: "evt.sender", Span: "0-10"}}},
		{"input.x in the main blueprint is outside a sub blueprint", "condition",
			cond(`input.x == "a"`), msg, nil,
			[]gotErr{{Path: "expr", Code: "input_outside_sub", Param: "input.x", Span: "0-7"}}},
		{"an undeclared plain input in a sub blueprint is unknown", "condition",
			cond(`input.foo == "a"`), sub, nil,
			[]gotErr{{Path: "expr", Code: "ref_unknown", Param: "input.foo", Span: "0-9"}}},
		{"every bad root of one expression is reported in order", "condition",
			cond(`evt.member.is_bot || input.x == "a"`), msg, nil,
			[]gotErr{
				{Path: "expr", Code: "ref_unknown", Param: "evt.member", Span: "0-10"},
				{Path: "expr", Code: "input_outside_sub", Param: "input.x", Span: "21-28"},
			}},
		{"evt.message.text on a message event is fine", "condition",
			cond(`evt.message.text == "/help"`), msg, nil, none},
		{"a declared plain input in a sub blueprint is fine", "condition",
			cond(`input.关键词 == "价格"`), sub, nil, none},
		{"run and blueprint variables are not checked here", "condition",
			cond(`run.at > 0 && d1.q.answer == "yes"`), msg, nil, none},
		{"a template reading input.x in the main blueprint is outside a sub blueprint", "send_message",
			fmt.Sprintf(sendCfg, "价格{{ input.x }}"), msg, nil,
			[]gotErr{{Path: "text", Code: "input_outside_sub", Param: "input.x", Span: "5-12"}}},
		{"template spans are UTF-16", "dm_admins",
			`{"to":"owner","selected":[],"text":"😀{{ evt.member.id }}"}`, msg, nil,
			[]gotErr{{Path: "text", Code: "ref_unknown", Param: "evt.member", Span: "5-15"}}},
		{"a template reading a declared plain input in a sub blueprint is fine", "send_message",
			fmt.Sprintf(sendCfg, "{{ input.关键词 }}"), sub, nil, none},
	})
}

func TestBindMaterialAndEnrich(t *testing.T) {
	msg, join, req := mainCtx("message"), mainCtx("member_join"), mainCtx("join_request")
	none := []gotErr{}
	runBindCases(t, []bindCase{
		{"message blocks on a member join do not match", "decision", decisionWith(`["member","message","sender"]`), join,
			map[string]Input{"material": ref("evt.member_join")},
			[]gotErr{{Path: "blocks/1", Code: "material_mismatch"}, {Path: "blocks/2", Code: "material_mismatch"}}},
		{"a join block on a join request does not match", "decision", decisionWith(`["join","join_request"]`), req,
			map[string]Input{"material": ref("evt.join_request")},
			[]gotErr{{Path: "blocks/0", Code: "material_mismatch"}}},
		{"a member block on a message event does not match", "decision", decisionWith(`["message","member"]`), msg,
			map[string]Input{"material": ref("evt.message")},
			[]gotErr{{Path: "blocks/1", Code: "material_mismatch"}}},
		{"config problems come before data input problems", "decision", decisionWith(`["message"]`), join,
			map[string]Input{"material": ref("evt.message")},
			[]gotErr{{Path: "blocks/0", Code: "material_mismatch"}, {Path: "inputs/material", Code: "ref_unknown", Param: "evt.message"}}},
		{"every message block on a message event matches", "decision", decisionWith(`["sender","reply","message"]`), msg,
			map[string]Input{"material": ref("evt.message")}, none},

		{"images on a member join's source does not apply", "event_source", `{"enrich":{"images":true}}`, join, nil,
			[]gotErr{{Path: "enrich/images", Code: "not_applicable"}}},
		{"images on a join request's source does not apply", "event_source", `{"enrich":{"images":true,"references":true}}`, req, nil,
			[]gotErr{{Path: "enrich/images", Code: "not_applicable"}}},
		{"images on a message source is fine", "event_source", `{"enrich":{"images":true,"references":true,"public_pages":true,"personal_channel":true}}`, msg, nil, none},
		{"the other enrichments on a member join's source are fine", "event_source", `{"enrich":{"images":false,"references":true,"public_pages":true,"personal_channel":true}}`, join, nil, none},
	})
}

func TestBindFillsSourceEvent(t *testing.T) {
	c := parseCfg(t, "event_source", `{"enrich":{"references":true}}`)
	if errs := Bind("event_source", c, mainCtx("member_join"), nil); len(errs) != 0 {
		t.Fatalf("Bind problems = %+v, want none", errs)
	}
	want := &EventSourceConfig{Event: "member_join", Enrich: Enrich{References: true}}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("config after Bind = %+v, want %+v", c, want)
	}
}
