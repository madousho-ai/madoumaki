package nodes

import "testing"

type pathWant struct {
	Type     string
	Nullable bool
}

func resolvePath(ctx ParseContext, path string) (pathWant, string) {
	info, code := ResolvePath(ctx, path)
	return pathWant{Type: info.Type, Nullable: info.Nullable}, code
}

func checkPath(ctx ParseContext, path, want string) (pathWant, string) {
	info, code := CheckPath(ctx, path, want)
	return pathWant{Type: info.Type, Nullable: info.Nullable}, code
}

func mainCtx(event string) ParseContext {
	return ParseContext{Event: event}
}

func subCtx(event string, inputs ...PlainInput) ParseContext {
	return ParseContext{Event: event, Inputs: inputs, InSub: true}
}

var subInputs = []PlainInput{
	{ID: "i_m", Name: "目标消息", Type: "message", Required: true},
	{ID: "i_p", Name: "目标", Type: "participant", Required: true},
	{ID: "i_kw", Name: "关键词", Type: "text", Required: true},
	{ID: "i_n", Name: "次数", Type: "number", Required: true},
	{ID: "i_b", Name: "严格", Type: "bool", Required: true},
}

func TestResolvePathEventProperties(t *testing.T) {
	cases := []struct {
		name string
		ctx  ParseContext
		path string
		want pathWant
	}{
		{"message event: evt is a message", mainCtx("message"), "evt", pathWant{"message", false}},
		{"message event: evt.message is a message", mainCtx("message"), "evt.message", pathWant{"message", false}},
		{"message event: evt.sender is a participant that may be nil", mainCtx("message"), "evt.sender", pathWant{"participant", true}},
		{"message event: evt.reply_message is a message that may be nil", mainCtx("message"), "evt.reply_message", pathWant{"message", true}},
		{"message event: evt.reply_sender is a participant that may be nil", mainCtx("message"), "evt.reply_sender", pathWant{"participant", true}},

		{"member join: evt is a member join", mainCtx("member_join"), "evt", pathWant{"member_join", false}},
		{"member join: evt.member_join is a member join", mainCtx("member_join"), "evt.member_join", pathWant{"member_join", false}},
		{"member join: evt.member is a participant", mainCtx("member_join"), "evt.member", pathWant{"participant", false}},
		{"member join: evt.inviter is a participant that may be nil", mainCtx("member_join"), "evt.inviter", pathWant{"participant", true}},

		{"join request: evt is a join request", mainCtx("join_request"), "evt", pathWant{"join_request", false}},
		{"join request: evt.join_request is a join request", mainCtx("join_request"), "evt.join_request", pathWant{"join_request", false}},
		{"join request: evt.applicant is a participant", mainCtx("join_request"), "evt.applicant", pathWant{"participant", false}},

		{"a sub blueprint reads evt of its start node's event", subCtx("member_join"), "evt.member", pathWant{"participant", false}},
		{"a sub blueprint with plain inputs still reads evt.sender as nullable", subCtx("message", subInputs...), "evt.sender", pathWant{"participant", true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, code := resolvePath(c.ctx, c.path)
			if code != "" {
				t.Fatalf("ResolvePath(%+v, %q) code = %q, want no error", c.ctx, c.path, code)
			}
			if got != c.want {
				t.Fatalf("ResolvePath(%+v, %q) = %+v, want %+v", c.ctx, c.path, got, c.want)
			}
		})
	}
}

func TestResolvePathPlainInputs(t *testing.T) {
	cases := []struct {
		name string
		path string
		want pathWant
	}{
		{"a message input is a message", "input.目标消息", pathWant{"message", false}},
		{"a participant input is a participant", "input.目标", pathWant{"participant", false}},
		{"a text input is text", "input.关键词", pathWant{"text", false}},
		{"a number input is a number", "input.次数", pathWant{"number", false}},
		{"a bool input is a bool", "input.严格", pathWant{"bool", false}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, code := resolvePath(subCtx("message", subInputs...), c.path)
			if code != "" {
				t.Fatalf("ResolvePath(sub, %q) code = %q, want no error", c.path, code)
			}
			if got != c.want {
				t.Fatalf("ResolvePath(sub, %q) = %+v, want %+v", c.path, got, c.want)
			}
		})
	}
}

func TestResolvePathErrors(t *testing.T) {
	cases := []struct {
		name string
		ctx  ParseContext
		path string
		code string
	}{
		{"evt.member is unknown on a message event", mainCtx("message"), "evt.member", "ref_unknown"},
		{"evt.applicant is unknown on a message event", mainCtx("message"), "evt.applicant", "ref_unknown"},
		{"evt.message is unknown on a member join", mainCtx("member_join"), "evt.message", "ref_unknown"},
		{"evt.sender is unknown on a join request", mainCtx("join_request"), "evt.sender", "ref_unknown"},
		{"evt.inviter is unknown on a join request", mainCtx("join_request"), "evt.inviter", "ref_unknown"},
		{"evt.reply_message is unknown on a member join", mainCtx("member_join"), "evt.reply_message", "ref_unknown"},
		{"a property no event has is unknown", mainCtx("message"), "evt.nope", "ref_unknown"},

		{"input.x without any plain input is unknown", subCtx("message"), "input.x", "ref_unknown"},
		{"input.x when only other names are declared is unknown", subCtx("message", subInputs...), "input.x", "ref_unknown"},
		{"a plain input is read by name, not by ID", subCtx("message", subInputs...), "input.i_kw", "ref_unknown"},
		{"input.x in the main blueprint is outside a sub blueprint", mainCtx("message"), "input.x", "input_outside_sub"},
		{"input.x in the main blueprint on a member join is outside a sub blueprint", mainCtx("member_join"), "input.x", "input_outside_sub"},

		{"evt.message.text is not a reference path", mainCtx("message"), "evt.message.text", "ref_unknown"},
		{"evt.sender.id is not a reference path", mainCtx("message"), "evt.sender.id", "ref_unknown"},
		{"input.<name>.<field> is not a reference path", subCtx("message", subInputs...), "input.目标.id", "ref_unknown"},
		{"run.at is not a reference path", mainCtx("message"), "run.at", "ref_unknown"},
		{"a blueprint variable is not a reference path", mainCtx("message"), "d1.answer", "ref_unknown"},
		{"evt with a trailing dot is not a reference path", mainCtx("message"), "evt.", "ref_unknown"},
		{"bare input is not a reference path", subCtx("message", subInputs...), "input", "ref_unknown"},
		{"input with a trailing dot is not a reference path", subCtx("message", subInputs...), "input.", "ref_unknown"},
		{"surrounding spaces are not a reference path", mainCtx("message"), " evt.message", "ref_unknown"},
		{"root names are case sensitive", mainCtx("message"), "EVT.message", "ref_unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, code := resolvePath(c.ctx, c.path); code != c.code {
				t.Fatalf("ResolvePath(%+v, %q) code = %q, want %q", c.ctx, c.path, code, c.code)
			}
		})
	}
}

func TestCheckPathAcceptsMatchingType(t *testing.T) {
	cases := []struct {
		name string
		ctx  ParseContext
		path string
		typ  string
		want pathWant
	}{
		{"a participant input takes evt.sender and keeps it nullable", mainCtx("message"), "evt.sender", "participant", pathWant{"participant", true}},
		{"a message input takes evt", mainCtx("message"), "evt", "message", pathWant{"message", false}},
		{"a message input takes evt.reply_message and keeps it nullable", mainCtx("message"), "evt.reply_message", "message", pathWant{"message", true}},
		{"a participant input takes evt.member", mainCtx("member_join"), "evt.member", "participant", pathWant{"participant", false}},
		{"a join request input takes evt.join_request", mainCtx("join_request"), "evt.join_request", "join_request", pathWant{"join_request", false}},
		{"a participant input takes a participant plain input", subCtx("message", subInputs...), "input.目标", "participant", pathWant{"participant", false}},
		{"a text input takes a text plain input", subCtx("message", subInputs...), "input.关键词", "text", pathWant{"text", false}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, code := checkPath(c.ctx, c.path, c.typ)
			if code != "" {
				t.Fatalf("CheckPath(%+v, %q, %q) code = %q, want no error", c.ctx, c.path, c.typ, code)
			}
			if got != c.want {
				t.Fatalf("CheckPath(%+v, %q, %q) = %+v, want %+v", c.ctx, c.path, c.typ, got, c.want)
			}
		})
	}
}

func TestCheckPathErrors(t *testing.T) {
	cases := []struct {
		name string
		ctx  ParseContext
		path string
		typ  string
		code string
	}{
		{"a participant input given evt.message is a type mismatch", mainCtx("message"), "evt.message", "participant", "ref_type"},
		{"a participant input given evt on a message event is a type mismatch", mainCtx("message"), "evt", "participant", "ref_type"},
		{"a message input given evt.sender is a type mismatch", mainCtx("message"), "evt.sender", "message", "ref_type"},
		{"a message input given evt.member_join is a type mismatch", mainCtx("member_join"), "evt.member_join", "message", "ref_type"},
		{"a join request input given evt.applicant is a type mismatch", mainCtx("join_request"), "evt.applicant", "join_request", "ref_type"},
		{"a participant input given a message plain input is a type mismatch", subCtx("message", subInputs...), "input.目标消息", "participant", "ref_type"},
		{"a text input given a number plain input is a type mismatch", subCtx("message", subInputs...), "input.次数", "text", "ref_type"},
		{"a bool input given a text plain input is a type mismatch", subCtx("message", subInputs...), "input.关键词", "bool", "ref_type"},
		{"an unknown property is unknown, not a type mismatch", mainCtx("message"), "evt.member", "participant", "ref_unknown"},
		{"an invalid path is unknown, not a type mismatch", mainCtx("message"), "evt.message.text", "text", "ref_unknown"},
		{"input in the main blueprint is outside a sub blueprint, not a type mismatch", mainCtx("message"), "input.x", "message", "input_outside_sub"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, code := checkPath(c.ctx, c.path, c.typ); code != c.code {
				t.Fatalf("CheckPath(%+v, %q, %q) code = %q, want %q", c.ctx, c.path, c.typ, code, c.code)
			}
		})
	}
}
