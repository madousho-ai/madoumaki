package nodes

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/material"
)

// branch leaves the optional name out when it is empty.
func branch(id, name, expr string) string {
	if name == "" {
		return fmt.Sprintf(`{"id":%q,"expr":%q}`, id, expr)
	}
	return fmt.Sprintf(`{"id":%q,"name":%q,"expr":%q}`, id, name, expr)
}

func switchOf(branches ...string) string {
	return `{"branches":[` + strings.Join(branches, ",") + `]}`
}

func nBranches(n int) string {
	bs := make([]string, n)
	for i := range bs {
		bs[i] = branch(fmt.Sprintf("b%d", i+1), "", `evt.message.text == "x"`)
	}
	return switchOf(bs...)
}

// spec US3 scenario: /help, /report and else.
var helpReport = switchOf(
	branch("b1", "/help", `evt.message.text == "/help"`),
	branch("b2", "/report", `evt.message.text startsWith "/report"`),
)

type evalView struct {
	Branch string
	Value  string
	Reads  []condexpr.Read
}

// switchStep is the step's chosen branch and its evals; an eval's value
// prints as true, false or error.
func switchStep(t *testing.T, res Result) (string, []evalView) {
	t.Helper()
	s := res.Step.Switch
	if s == nil {
		t.Fatal("step has no switch output")
	}
	out := []evalView{}
	for _, e := range s.Evals {
		val := "error"
		if e.Value != nil && e.Error == nil {
			val = strconv.FormatBool(*e.Value)
		}
		out = append(out, evalView{Branch: e.Branch, Value: val, Reads: e.Reads})
	}
	return s.Branch, out
}

func textEnv(text string) *macroEnv {
	return &macroEnv{event: "message", snap: messageSnap(&material.Message{ID: 5, From: &carol, Text: material.OptString(text)})}
}

func readText(text string) []condexpr.Read {
	return []condexpr.Read{{Path: "evt.message.text", Value: text}}
}

// FR-037: evaluated top down, the first true branch wins and nothing after it
// is evaluated; none true goes to else. The step holds every eval up to the hit.
func TestSwitchTakesTheFirstTrueBranch(t *testing.T) {
	cases := []struct {
		name  string
		cfg   string
		text  string
		port  string
		evals []evalView
	}{
		{"the first branch", helpReport, "/help", "b1", []evalView{{"b1", "true", readText("/help")}}},
		// E23.
		{"the second branch", helpReport, "/report x", "b2", []evalView{
			{"b1", "false", readText("/report x")}, {"b2", "true", readText("/report x")},
		}},
		{"no branch", helpReport, "你好", "else", []evalView{
			{"b1", "false", readText("你好")}, {"b2", "false", readText("你好")},
		}},
		{"two true branches: the upper one, the lower one not evaluated", switchOf(
			branch("b1", "", `evt.message.text == "/help"`),
			branch("b2", "", `evt.message.text startsWith "/"`),
			branch("b3", "", `evt.message.text startsWith "/r"`),
		), "/report", "b2", []evalView{{"b1", "false", readText("/report")}, {"b2", "true", readText("/report")}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := runBound(t, textEnv(c.text), "switch", c.cfg)

			if err != nil {
				t.Fatalf("Run error = %v", err)
			}
			hit, evals := switchStep(t, res)
			if res.Port != c.port || hit != c.port || !reflect.DeepEqual(evals, c.evals) {
				t.Fatalf("port %q, branch %q, evals %+v; want %q, %q, %+v", res.Port, hit, evals, c.port, c.port, c.evals)
			}
		})
	}
}

// E24 and spec US3 scenario 7: a branch expression that errors fails the node,
// like a condition node, and no later branch is evaluated.
func TestSwitchFailsOnABranchExpressionError(t *testing.T) {
	cfg := switchOf(branch("b1", "", `evt.message.nosuch == 1`), branch("b2", "", `true`))

	res, err := runBound(t, textEnv("/help"), "switch", cfg)

	var ee *ExprError
	if !errors.As(err, &ee) || ee.Issue.Code != "expr_unknown_field" || res.Port != "" {
		t.Fatalf("Run = port %q, err %v; want no port and an ExprError expr_unknown_field", res.Port, err)
	}
	if _, evals := switchStep(t, res); !reflect.DeepEqual(evals, []evalView{{"b1", "error", nil}}) {
		t.Fatalf("evals = %+v, want only b1 with an error", evals)
	}
}

func TestSwitchPortsAreTheBranchesInOrderThenElse(t *testing.T) {
	k, ok := Get("switch")
	if !ok {
		t.Fatal(`Get("switch") not found`)
	}
	cfg := parseCfg(t, "switch", switchOf(branch("b2", "", `true`), branch("b1", "", `false`)))
	want := []Port{
		{Name: "in", Kind: "exec_in", Required: true},
		{Name: "b2", Kind: "exec_out"}, {Name: "b1", Kind: "exec_out"}, {Name: "else", Kind: "exec_out"},
	}
	if got := k.Ports(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("Ports = %+v, want %+v", got, want)
	}
}

// FR-037: at most 20 branches; the name is optional, so an empty one is no name.
func TestSwitchAcceptsTwentyBranchesAndUnnamedOnes(t *testing.T) {
	cases := []struct{ name, raw string }{
		{"20 branches", nBranches(20)},
		{"a branch without a name", switchOf(branch("b1", "", `true`))},
		{"a branch with an empty name", `{"branches":[{"id":"b1","name":"","expr":"true"}]}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			parseCfg(t, "switch", c.raw)
		})
	}
}

// A parsed switch is written back by MarshalJSON (export, turning off switches); what it writes must parse again.
func TestSwitchConfigSurvivesARoundTrip(t *testing.T) {
	raw := switchOf(branch("b1", "/help", `evt.message.text == "/help"`), branch("b2", "", `true`))
	b, err := json.Marshal(parseCfg(t, "switch", raw))
	if err != nil {
		t.Fatal(err)
	}

	if got, want := parseCfg(t, "switch", string(b)), parseCfg(t, "switch", raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("config after a round trip = %+v, want %+v", got, want)
	}
}

func TestSwitchParseConfig(t *testing.T) {
	runParseErrCases(t, "switch", []parseCase{
		{"21 branches", nBranches(21), []gotErr{{Path: "branches", Code: "too_many"}}},
		{"a branch ID used twice", switchOf(branch("b1", "", `true`), branch("b1", "", `false`)),
			[]gotErr{{Path: "branches/1/id", Code: "duplicate"}}},
		{"a branch without an expression", switchOf(branch("b1", "", ``)), []gotErr{{Path: "branches/0/expr", Code: "required"}}},
		// A branch ID names an execution output, so the fixed port names are taken; reserved as for the
		// decision option "uncertain".
		{"a branch ID that is the else output", switchOf(branch("else", "", `true`)), []gotErr{{Path: "branches/0/id", Code: "reserved"}}},
		{"a branch ID that is the execution input", switchOf(branch("in", "", `true`)), []gotErr{{Path: "branches/0/id", Code: "reserved"}}},
		{"a branch ID with a space", switchOf(branch("b 1", "", `true`)), []gotErr{{Path: "branches/0/id", Code: "invalid_chars"}}},
	})
}

func TestSwitchBindsBranchExpressionsToTheEventOfTheLine(t *testing.T) {
	cfg := parseCfg(t, "switch", helpReport)

	got := flat(Bind("switch", cfg, ParseContext{Event: "member_join"}, nil))

	want := []gotErr{
		{Path: "branches/0/expr", Code: "ref_unknown", Param: "evt.message", Span: "0-11"},
		{Path: "branches/1/expr", Code: "ref_unknown", Param: "evt.message", Span: "0-11"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Bind problems = %+v, want %+v", got, want)
	}
}
