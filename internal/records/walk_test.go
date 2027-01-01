package records

import (
	"encoding/json"
	"slices"
	"testing"
)

var (
	mainBP = FrameBlueprint{ID: 7, Key: "main", Name: "主蓝图", Version: 12}
	adBP   = FrameBlueprint{ID: 9, Key: "k3f9a2", Name: "广告检测", Version: 3}
	welBP  = FrameBlueprint{ID: 11, Key: "k77xq1", Name: "欢迎", Version: 1}
)

func step(node string) Step { return Step{NodeID: node, Kind: "delete_message", Status: StatusOK} }

func callStep(node, end string, f *Frame) Step {
	return Step{NodeID: node, Kind: "call_blueprint", Status: StatusOK, Call: &Call{End: end, Frame: f}}
}

// nestedTrace: main calls 广告检测 twice (two frames), 欢迎 once, and a bypassed call that entered no frame.
func nestedTrace() Trace {
	return Trace{
		V:    TraceVersion,
		Task: "0f3a9c",
		Main: Frame{Blueprint: mainBP, Steps: []Step{
			step("m1"),
			callStep("c1", CallReturned, &Frame{Blueprint: adBP, Steps: []Step{step("a1"), step("a2")}}),
			step("m2"),
			callStep("c2", CallStopped, &Frame{Blueprint: adBP, Steps: []Step{step("a3")}}),
			callStep("c3", CallBypassed, nil),
			callStep("c4", CallFailed, &Frame{Blueprint: welBP, Steps: []Step{step("w1")}}),
			step("m3"),
		}},
	}
}

type visit struct {
	Blueprint string
	Node      string
}

func walkAll(t Trace) []visit {
	var got []visit
	Walk(t, func(bp FrameBlueprint, st Step) { got = append(got, visit{bp.Key, st.NodeID}) })
	return got
}

func TestWalkVisitsACallStepThenItsFrameThenTheCallersNextStep(t *testing.T) {
	want := []visit{
		{"main", "m1"},
		{"main", "c1"},
		{"k3f9a2", "a1"},
		{"k3f9a2", "a2"},
		{"main", "m2"},
		{"main", "c2"},
		{"k3f9a2", "a3"},
		{"main", "c3"},
		{"main", "c4"},
		{"k77xq1", "w1"},
		{"main", "m3"},
	}
	if got := walkAll(nestedTrace()); !slices.Equal(got, want) {
		t.Fatalf("Walk order\n got %v\nwant %v", got, want)
	}
}

func TestWalkGivesEachStepTheWholeBlueprintOfItsFrame(t *testing.T) {
	got := map[string]FrameBlueprint{}
	Walk(nestedTrace(), func(bp FrameBlueprint, st Step) { got[st.NodeID] = bp })
	want := map[string]FrameBlueprint{
		"m1": mainBP, "c1": mainBP, "m2": mainBP, "c2": mainBP, "c3": mainBP, "c4": mainBP, "m3": mainBP,
		"a1": adBP, "a2": adBP, "a3": adBP,
		"w1": welBP,
	}
	if len(got) != len(want) {
		t.Fatalf("visited %d distinct steps, want %d: %v", len(got), len(want), got)
	}
	for node, bp := range want {
		if got[node] != bp {
			t.Errorf("step %s: blueprint %+v, want %+v", node, got[node], bp)
		}
	}
}

func TestWalkDoesNotExpandACallWithoutAFrame(t *testing.T) {
	tr := Trace{V: TraceVersion, Main: Frame{Blueprint: mainBP, Steps: []Step{
		callStep("c1", CallBypassed, nil),
		{NodeID: "c2", Kind: "call_blueprint", Status: StatusFailed, Call: &Call{End: CallFailed}},
	}}}
	want := []visit{{"main", "c1"}, {"main", "c2"}}
	if got := walkAll(tr); !slices.Equal(got, want) {
		t.Fatalf("Walk order\n got %v\nwant %v", got, want)
	}
}

func TestWalkOnATraceWithNoStepsVisitsNothing(t *testing.T) {
	if got := walkAll(Trace{V: TraceVersion, Main: Frame{Blueprint: mainBP}}); len(got) != 0 {
		t.Fatalf("Walk visited %v, want nothing", got)
	}
}

func TestSubTraceIDIsTaskDashBlueprintID(t *testing.T) {
	cases := []struct {
		task string
		bp   int64
		want string
	}{
		{"9f86d081884c7d659a2feaa0c55ad015", 9, "9f86d081884c7d659a2feaa0c55ad015-9"},
		{"9f86d081884c7d659a2feaa0c55ad015", 123456789, "9f86d081884c7d659a2feaa0c55ad015-123456789"},
	}
	for _, c := range cases {
		if got := SubTraceID(c.task, c.bp); got != c.want {
			t.Errorf("SubTraceID(%q, %d) = %q, want %q", c.task, c.bp, got, c.want)
		}
	}
}

// Intake task IDs are 32 lowercase hex characters (16 random bytes), so they never contain '-';
// an all-digit ID is a valid hex string and must not be mistaken for a sub-blueprint suffix.
func TestTaskOfTraceRecoversTheTaskFromBothKindsOfTraceID(t *testing.T) {
	cases := []struct {
		name    string
		traceID string
		want    string
	}{
		{"main blueprint log is named by the task", "9f86d081884c7d659a2feaa0c55ad015", "9f86d081884c7d659a2feaa0c55ad015"},
		{"sub blueprint log drops -{blueprint id}", "9f86d081884c7d659a2feaa0c55ad015-9", "9f86d081884c7d659a2feaa0c55ad015"},
		{"multi-digit blueprint id", "9f86d081884c7d659a2feaa0c55ad015-123456789", "9f86d081884c7d659a2feaa0c55ad015"},
		{"all-digit task, main blueprint", "12345678901234567890123456789012", "12345678901234567890123456789012"},
		{"all-digit task, sub blueprint", "12345678901234567890123456789012-42", "12345678901234567890123456789012"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := TaskOfTrace(c.traceID); got != c.want {
				t.Fatalf("TaskOfTrace(%q) = %q, want %q", c.traceID, got, c.want)
			}
		})
	}
}

func TestTraceJSONIsVersion4WithoutRemovedKeys(t *testing.T) {
	commit := int64(42)
	tr := nestedTrace()
	tr.Commit = &commit
	b, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatal(err)
	}
	if string(top["v"]) != "4" {
		t.Fatalf(`"v" = %s, want 4`, top["v"])
	}
	if string(top["commit"]) != "42" {
		t.Fatalf(`"commit" = %s, want 42`, top["commit"])
	}
	for _, k := range []string{"stopped_folder", "facts", "held", "steps", "blueprint_id", "blueprint_name", "version", "version_id"} {
		if _, ok := top[k]; ok {
			t.Errorf("top-level key %q present, want absent", k)
		}
	}

	var doc struct {
		Main struct {
			Blueprint map[string]any               `json:"blueprint"`
			Steps     []map[string]json.RawMessage `json:"steps"`
		} `json:"main"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	wantBP := map[string]any{"id": float64(7), "key": "main", "name": "主蓝图", "version": float64(12)}
	if len(doc.Main.Blueprint) != len(wantBP) {
		t.Fatalf("main.blueprint = %v, want %v", doc.Main.Blueprint, wantBP)
	}
	for k, v := range wantBP {
		if doc.Main.Blueprint[k] != v {
			t.Errorf("main.blueprint.%s = %v, want %v", k, doc.Main.Blueprint[k], v)
		}
	}
	if len(doc.Main.Steps) != 7 {
		t.Fatalf("main.steps has %d steps, want 7", len(doc.Main.Steps))
	}
	for i, st := range doc.Main.Steps {
		if _, ok := st["held"]; ok {
			t.Errorf("main.steps[%d] has key \"held\"", i)
		}
	}
	var call struct {
		End   string `json:"end"`
		Frame struct {
			Blueprint json.RawMessage              `json:"blueprint"`
			Steps     []map[string]json.RawMessage `json:"steps"`
		} `json:"frame"`
	}
	if err := json.Unmarshal(doc.Main.Steps[1]["call"], &call); err != nil {
		t.Fatal(err)
	}
	if call.End != "returned" {
		t.Errorf("main.steps[1].call.end = %q, want returned", call.End)
	}
	if got := string(call.Frame.Blueprint); got != `{"id":9,"key":"k3f9a2","name":"广告检测","version":3}` {
		t.Errorf("main.steps[1].call.frame.blueprint = %s", got)
	}
	if len(call.Frame.Steps) != 2 {
		t.Fatalf("main.steps[1].call.frame.steps has %d steps, want 2", len(call.Frame.Steps))
	}
	for i, st := range call.Frame.Steps {
		if _, ok := st["held"]; ok {
			t.Errorf("call frame steps[%d] has key \"held\"", i)
		}
	}
	if got := string(doc.Main.Steps[4]["call"]); got != `{"end":"bypassed"}` {
		t.Errorf("bypassed call = %s, want {\"end\":\"bypassed\"}", got)
	}
}
