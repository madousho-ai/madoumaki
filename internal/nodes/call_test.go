package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/material"
)

var calleeSig = Signature{Event: "message", Inputs: []PlainInput{
	{ID: "i_m", Name: "目标", Type: "message", Required: true},
	{ID: "i_p", Name: "对象", Type: "participant"},
	{ID: "i_kw", Name: "关键词", Type: "text"},
	{ID: "i_n", Name: "次数", Type: "number", Default: json.RawMessage(`3`)},
	{ID: "i_b", Name: "严格", Type: "bool"},
}}

func callCtx() ParseContext {
	return ParseContext{Event: "message", Callees: map[string]Signature{"k1": calleeSig}}
}

// boundCall is a call node on k1 after Bind attached calleeSig.
func boundCall(t *testing.T) *CallConfig {
	t.Helper()
	c := parseCfg(t, "call_blueprint", `{"blueprint":"k1"}`)
	if errs := Bind("call_blueprint", c, callCtx(), map[string]Input{"i_m": ref("evt.message")}); len(errs) != 0 {
		t.Fatalf("Bind problems = %+v, want none", errs)
	}
	return c.(*CallConfig)
}

func TestCallParseConfig(t *testing.T) {
	for _, key := range []string{"k1", "A-z_9", strings.Repeat("k", 16)} {
		t.Run("key "+key+" is accepted", func(t *testing.T) {
			got := parseCfg(t, "call_blueprint", `{"blueprint":"`+key+`"}`)
			if want := (&CallConfig{Blueprint: key}); !reflect.DeepEqual(got, want) {
				t.Fatalf("config = %+v, want %+v", got, want)
			}
		})
	}
	runParseErrCases(t, "call_blueprint", []parseCase{
		{"a missing blueprint is required", `{}`, []gotErr{{Path: "blueprint", Code: "required"}}},
		{"a null blueprint is required", `{"blueprint":null}`, []gotErr{{Path: "blueprint", Code: "required"}}},
		// ★ The code for a key that does not match the format is the implementation's.
		{"a 17-character key is invalid", `{"blueprint":"` + strings.Repeat("k", 17) + `"}`, []gotErr{{Path: "blueprint", Code: "invalid_chars"}}},
		{"an empty key is invalid", `{"blueprint":""}`, []gotErr{{Path: "blueprint", Code: "invalid_chars"}}},
		{"a key with a dot is invalid", `{"blueprint":"k.1"}`, []gotErr{{Path: "blueprint", Code: "invalid_chars"}}},
		{"a non-string key is an unknown value", `{"blueprint":7}`, []gotErr{{Path: "blueprint", Code: "unknown_value"}}},
		{"the callee's signature is not stored", `{"blueprint":"k1","callee":{}}`, []gotErr{{Path: "callee", Code: "unknown_value"}}},
	})
}

func TestCallMarshalJSONWritesOnlyTheKey(t *testing.T) {
	got, err := json.Marshal(boundCall(t))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"blueprint":"k1"}` {
		t.Fatalf("MarshalJSON = %s, want {\"blueprint\":\"k1\"}", got)
	}
}

var callExecPorts = []Port{
	{Name: "in", Kind: "exec_in", Required: true},
	{Name: "out", Kind: "exec_out"},
	{Name: "failed", Kind: "exec_out"},
}

func TestCallPorts(t *testing.T) {
	k, _ := Get("call_blueprint")
	t.Run("without a signature: in, out and failed only", func(t *testing.T) {
		if got := k.Ports(parseCfg(t, "call_blueprint", `{"blueprint":"k1"}`)); !reflect.DeepEqual(got, callExecPorts) {
			t.Fatalf("Ports = %+v, want %+v", got, callExecPorts)
		}
		if got := k.Ports(nil); !reflect.DeepEqual(got, callExecPorts) {
			t.Fatalf("Ports(nil) = %+v, want %+v", got, callExecPorts)
		}
	})
	t.Run("with a signature: one data input per plain input, by ID, in signature order", func(t *testing.T) {
		want := append(append([]Port(nil), callExecPorts...),
			Port{Name: "i_m", Kind: "data_in", Type: "message", Required: true},
			Port{Name: "i_p", Kind: "data_in", Type: "participant"},
			Port{Name: "i_kw", Kind: "data_in", Type: "text"},
			Port{Name: "i_n", Kind: "data_in", Type: "number"},
			Port{Name: "i_b", Kind: "data_in", Type: "bool"},
		)
		if got := k.Ports(boundCall(t)); !reflect.DeepEqual(got, want) {
			t.Fatalf("Ports =\n  %+v\nwant\n  %+v", got, want)
		}
	})
	t.Run("binding again without the callee drops its data inputs", func(t *testing.T) {
		c := boundCall(t)
		Bind("call_blueprint", c, mainCtx("message"), nil)
		if got := k.Ports(c); !reflect.DeepEqual(got, callExecPorts) {
			t.Fatalf("Ports = %+v, want %+v", got, callExecPorts)
		}
	})
}

func TestCallKind(t *testing.T) {
	k, _ := Get("call_blueprint")
	if got := k.RefPrefix(); got != "call" {
		t.Fatalf("RefPrefix = %q, want call", got)
	}
	if info, _ := Info("call_blueprint"); info.Placement != "main" || info.Macro {
		t.Fatalf("Info(call_blueprint) = %+v, want placement main, not a macro", info)
	}
}

func TestCallBindInputs(t *testing.T) {
	const cfg = `{"blueprint":"k1"}`
	ctx := callCtx()
	m := ref("evt.message")
	none := []gotErr{}
	runBindCases(t, []bindCase{
		{"every input filled the way its type takes", "call_blueprint", cfg, ctx,
			map[string]Input{"i_m": m, "i_p": ref("evt.reply_sender"), "i_kw": cnst(`"价格"`), "i_n": cnst(`5`), "i_b": cnst(`true`)}, none},
		{"optional inputs left out are fine", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m}, none},
		{"FR-051: a decimal number constant is fine", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_n": cnst(`5.0`)}, none},
		{"a 2000-character text constant is fine", "call_blueprint", cfg, ctx,
			map[string]Input{"i_m": m, "i_kw": cnst(`"` + strings.Repeat("字", 2000) + `"`)}, none},

		{"G12: a required input left out is input_required, named after the plain input", "call_blueprint", cfg, ctx, nil,
			[]gotErr{{Path: "inputs/i_m", Code: "input_required", Param: "目标"}}},
		{"inputs are stored by plain input ID, not by name", "call_blueprint", cfg, ctx, map[string]Input{"目标": m},
			[]gotErr{{Path: "inputs/i_m", Code: "input_required", Param: "目标"}, {Path: "inputs/目标", Code: "input_unknown"}}},
		{"G13: an input the signature does not have is input_unknown, sorted", "call_blueprint", cfg, ctx,
			map[string]Input{"i_m": m, "i_z": cnst(`1`), "i_a": ref("evt.sender")},
			[]gotErr{{Path: "inputs/i_a", Code: "input_unknown"}, {Path: "inputs/i_z", Code: "input_unknown"}}},

		// ★ not_applicable for the wrong kind of value is the implementation's code (FR-052 gives the rule only).
		{"a constant for a message input does not apply", "call_blueprint", cfg, ctx, map[string]Input{"i_m": cnst(`"hi"`)},
			[]gotErr{{Path: "inputs/i_m", Code: "not_applicable"}}},
		{"a constant for a participant input does not apply", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_p": cnst(`11`)},
			[]gotErr{{Path: "inputs/i_p", Code: "not_applicable"}}},
		{"a reference for a text input does not apply", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_kw": ref("evt.message")},
			[]gotErr{{Path: "inputs/i_kw", Code: "not_applicable"}}},
		{"a reference for a number input does not apply", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_n": ref("evt")},
			[]gotErr{{Path: "inputs/i_n", Code: "not_applicable"}}},
		{"a reference for a bool input does not apply", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_b": ref("evt")},
			[]gotErr{{Path: "inputs/i_b", Code: "not_applicable"}}},

		{"an input with both ref and const is an unknown value", "call_blueprint", cfg, ctx,
			map[string]Input{"i_m": {Ref: "evt.message", Const: json.RawMessage(`"x"`)}},
			[]gotErr{{Path: "inputs/i_m", Code: "unknown_value"}}},
		{"an input with neither ref nor const is an unknown value", "call_blueprint", cfg, ctx,
			map[string]Input{"i_m": m, "i_kw": {}},
			[]gotErr{{Path: "inputs/i_kw", Code: "unknown_value"}}},
		{"a number constant for a text input is an unknown value", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_kw": cnst(`1`)},
			[]gotErr{{Path: "inputs/i_kw", Code: "unknown_value"}}},
		{"a text constant for a number input is an unknown value", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_n": cnst(`"5"`)},
			[]gotErr{{Path: "inputs/i_n", Code: "unknown_value"}}},
		{"a text constant for a bool input is an unknown value", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_b": cnst(`"true"`)},
			[]gotErr{{Path: "inputs/i_b", Code: "unknown_value"}}},
		{"a 2001-character text constant is too long", "call_blueprint", cfg, ctx,
			map[string]Input{"i_m": m, "i_kw": cnst(`"` + strings.Repeat("字", 2001) + `"`)},
			[]gotErr{{Path: "inputs/i_kw", Code: "too_long"}}},

		{"a message input given evt.sender is a type mismatch", "call_blueprint", cfg, ctx, map[string]Input{"i_m": ref("evt.sender")},
			[]gotErr{{Path: "inputs/i_m", Code: "ref_type", Param: "evt.sender"}}},
		{"a participant input given evt.message is a type mismatch", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_p": ref("evt.message")},
			[]gotErr{{Path: "inputs/i_p", Code: "ref_type", Param: "evt.message"}}},
		{"evt.member on a message event line is unknown", "call_blueprint", cfg, ctx, map[string]Input{"i_m": m, "i_p": ref("evt.member")},
			[]gotErr{{Path: "inputs/i_p", Code: "ref_unknown", Param: "evt.member"}}},
		{"input.x in the main blueprint is outside a sub blueprint", "call_blueprint", cfg, ctx, map[string]Input{"i_m": ref("input.x")},
			[]gotErr{{Path: "inputs/i_m", Code: "input_outside_sub", Param: "input.x"}}},

		{"problems come in signature order, then unknown inputs", "call_blueprint", cfg, ctx,
			map[string]Input{"i_p": cnst(`1`), "i_kw": ref("evt"), "i_zz": cnst(`1`)},
			[]gotErr{
				{Path: "inputs/i_m", Code: "input_required", Param: "目标"},
				{Path: "inputs/i_p", Code: "not_applicable"},
				{Path: "inputs/i_kw", Code: "not_applicable"},
				{Path: "inputs/i_zz", Code: "input_unknown"},
			}},

		{"a key missing from Callees reports nothing about inputs", "call_blueprint", `{"blueprint":"k2"}`, ctx,
			map[string]Input{"i_m": cnst(`1`), "i_q": ref("evt.member")}, none},
		{"no Callees at all reports nothing about inputs", "call_blueprint", cfg, mainCtx("message"), nil, none},
	})
}

func TestCallReadInputs(t *testing.T) {
	reply := &material.Message{ID: 4, From: &bob}
	withReply := &material.Message{ID: 5, From: &alice, Reply: reply}
	plain := &material.Message{ID: 6, From: &carol}
	cases := []struct {
		name       string
		frame      Frame
		inputs     map[string]Input
		wantValues map[string]Value
		wantTraces map[string]InputTrace
	}{
		{"references and constants both come back as Args; a reference keeps its snapshot property",
			Frame{Evt: EvtValue("message", messageSnap(withReply))},
			map[string]Input{"i_m": ref("evt.message"), "i_p": ref("evt.reply_sender"), "i_kw": cnst(`"价格"`), "i_n": cnst(`5`), "i_b": cnst(`true`)},
			map[string]Value{
				"i_m":  Arg{Value: MessageValue{Message: withReply, Current: true}, Snapshot: "message"},
				"i_p":  Arg{Value: bobP, Snapshot: "reply_sender"},
				"i_kw": Arg{Value: "价格"},
				"i_n":  Arg{Value: float64(5)},
				"i_b":  Arg{Value: true},
			},
			map[string]InputTrace{
				"i_m":  {Ref: "evt.message", Got: InputGot{Snapshot: "message"}},
				"i_p":  {Ref: "evt.reply_sender", Got: InputGot{Snapshot: "reply_sender"}},
				"i_kw": {Const: json.RawMessage(`"价格"`), Got: InputGot{Value: "价格"}},
				"i_n":  {Const: json.RawMessage(`5`), Got: InputGot{Value: float64(5)}},
				"i_b":  {Const: json.RawMessage(`true`), Got: InputGot{Value: true}},
			}},
		// ★ Defaults are filled in by Run, not here.
		{"optional inputs left out are absent",
			Frame{Evt: EvtValue("message", messageSnap(plain))},
			map[string]Input{"i_m": ref("evt")},
			map[string]Value{"i_m": Arg{Value: MessageValue{Message: plain, Current: true}, Snapshot: "message"}},
			map[string]InputTrace{"i_m": {Ref: "evt", Got: InputGot{Snapshot: "message"}}}},
		{"an optional reference that is nil this time is an Arg with a nil value",
			Frame{Evt: EvtValue("message", messageSnap(plain))},
			map[string]Input{"i_m": ref("evt.message"), "i_p": ref("evt.reply_sender")},
			map[string]Value{
				"i_m": Arg{Value: MessageValue{Message: plain, Current: true}, Snapshot: "message"},
				"i_p": Arg{Snapshot: "reply_sender"},
			},
			map[string]InputTrace{
				"i_m": {Ref: "evt.message", Got: InputGot{Snapshot: "message"}},
				"i_p": {Ref: "evt.reply_sender", Got: InputGot{Snapshot: "reply_sender", Nil: true}},
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			values, traces, err := ReadInputs("call_blueprint", boundCall(t), c.frame, c.inputs)
			if err != nil {
				t.Fatalf("ReadInputs error = %v, want none", err)
			}
			if !reflect.DeepEqual(values, c.wantValues) {
				t.Errorf("values =\n  %#v\nwant\n  %#v", values, c.wantValues)
			}
			if !reflect.DeepEqual(traces, c.wantTraces) {
				t.Errorf("traces =\n  %+v\nwant\n  %+v", traces, c.wantTraces)
			}
		})
	}
}

// research R8 sends a required input that reads nil to the call node's failed
// output; turning this error into that is the executor's job (T075).
func TestCallReadInputsRequiredNil(t *testing.T) {
	plain := &material.Message{ID: 6, From: &carol}
	values, traces, err := ReadInputs("call_blueprint", boundCall(t),
		Frame{Evt: EvtValue("message", messageSnap(plain))}, map[string]Input{"i_m": ref("evt.reply_message")})
	var nilErr *NilInputError
	if !errors.As(err, &nilErr) {
		t.Fatalf("ReadInputs error = %v, want *NilInputError", err)
	}
	if *nilErr != (NilInputError{Input: "i_m", Ref: "evt.reply_message"}) {
		t.Fatalf("NilInputError = %+v, want {Input: i_m, Ref: evt.reply_message}", *nilErr)
	}
	if values != nil || traces != nil {
		t.Fatalf("ReadInputs on error = %#v, %+v; want nil maps", values, traces)
	}
}

type callerEnv struct {
	Env

	got []CallRequest
	res CallResult
	err error
}

func (e *callerEnv) Call(_ context.Context, req CallRequest) (CallResult, error) {
	e.got = append(e.got, req)
	return e.res, e.err
}

func runCall(t *testing.T, env Env, c Config, in map[string]Value) (Result, error) {
	t.Helper()
	k, _ := Get("call_blueprint")
	return k.Run(t.Context(), env, c, in)
}

func TestCallRunRequest(t *testing.T) {
	msg := Arg{Value: MessageValue{Message: &material.Message{ID: 6}, Current: true}, Snapshot: "message"}
	cases := []struct {
		name string
		sig  Signature
		in   map[string]Value
		want map[string]Arg
	}{
		{"inputs are passed by name; optional ones left out take their default or nil", calleeSig,
			map[string]Value{"i_m": msg},
			map[string]Arg{"目标": msg, "对象": {}, "关键词": {}, "次数": {Value: float64(3)}, "严格": {}}},
		{"a value filled in wins over the default", calleeSig,
			map[string]Value{"i_m": msg, "i_p": Arg{Value: bobP, Snapshot: "reply_sender"}, "i_kw": Arg{Value: "价格"}, "i_n": Arg{Value: float64(7)}, "i_b": Arg{Value: false}},
			map[string]Arg{"目标": msg, "对象": {Value: bobP, Snapshot: "reply_sender"}, "关键词": {Value: "价格"}, "次数": {Value: float64(7)}, "严格": {Value: false}}},
		{"FR-051: a 5.0 default reads as the number 5", Signature{Event: "message", Inputs: []PlainInput{
			{ID: "i_n", Name: "n", Type: "number", Default: json.RawMessage(`5.0`)},
			{ID: "i_t", Name: "t", Type: "text", Default: json.RawMessage(`"默认"`)},
			{ID: "i_b", Name: "b", Type: "bool", Default: json.RawMessage(`true`)},
		}}, map[string]Value{},
			map[string]Arg{"n": {Value: float64(5)}, "t": {Value: "默认"}, "b": {Value: true}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sig := c.sig
			env := &callerEnv{res: CallResult{End: CallReturned}}
			_, err := runCall(t, env, &CallConfig{Blueprint: "k1", Callee: &sig}, c.in)
			if err != nil {
				t.Fatalf("Run error = %v, want none", err)
			}
			want := []CallRequest{{Blueprint: "k1", Callee: c.sig, Inputs: c.want}}
			if !reflect.DeepEqual(env.got, want) {
				t.Fatalf("Call requests =\n  %#v\nwant\n  %#v", env.got, want)
			}
		})
	}
}

func TestCallRunEnds(t *testing.T) {
	cases := []struct {
		end  string
		want Result
	}{
		{"returned", Result{Port: "out"}},
		{"failed", Result{Port: "failed"}},
		{"stopped", Result{Stop: true}},
		// R8: a bypassed call goes on through the execution output.
		{"bypassed", Result{Port: "out"}},
	}
	for _, c := range cases {
		t.Run(c.end, func(t *testing.T) {
			env := &callerEnv{res: CallResult{End: c.end}}
			got, err := runCall(t, env, boundCall(t), map[string]Value{"i_m": Arg{}})
			if err != nil {
				t.Fatalf("Run error = %v, want none", err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Run = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestCallRunErrors(t *testing.T) {
	t.Run("an error from Call is returned as it is", func(t *testing.T) {
		boom := errors.New("boom")
		env := &callerEnv{err: boom, res: CallResult{End: CallReturned}}
		got, err := runCall(t, env, boundCall(t), nil)
		if !errors.Is(err, boom) || !reflect.DeepEqual(got, Result{}) {
			t.Fatalf("Run = %+v, %v; want {}, boom", got, err)
		}
	})
	t.Run("an environment that cannot call", func(t *testing.T) {
		got, err := runCall(t, adminsEnv{}, boundCall(t), nil)
		if !errors.Is(err, ErrCallUnsupported) || !reflect.DeepEqual(got, Result{}) {
			t.Fatalf("Run = %+v, %v; want {}, ErrCallUnsupported", got, err)
		}
	})
	t.Run("a call node that was not bound to its callee", func(t *testing.T) {
		env := &callerEnv{res: CallResult{End: CallReturned}}
		got, err := runCall(t, env, parseCfg(t, "call_blueprint", `{"blueprint":"k1"}`), nil)
		if !errors.Is(err, ErrCalleeUnbound) || !reflect.DeepEqual(got, Result{}) {
			t.Fatalf("Run = %+v, %v; want {}, ErrCalleeUnbound", got, err)
		}
		if len(env.got) != 0 {
			t.Fatalf("Call was invoked %d times, want 0", len(env.got))
		}
	})
}

func TestCallRunRejectsAnEndItDoesNotKnow(t *testing.T) {
	// "aborted" is only a trace value: the executor reports an abort as an error, never as an end.
	for _, end := range []string{"", "aborted", "returned "} {
		t.Run(end, func(t *testing.T) {
			env := &callerEnv{res: CallResult{End: end}}
			got, err := runCall(t, env, boundCall(t), map[string]Value{"i_m": Arg{}})
			if !errors.Is(err, ErrCallEndUnknown) || !reflect.DeepEqual(got, Result{}) {
				t.Fatalf("Run = %+v, %v; want {}, ErrCallEndUnknown", got, err)
			}
		})
	}
}
