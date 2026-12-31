package exportpack

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
)

// noGraphs is a group whose commit and every version were removed by GC.
func noGraphs(t *testing.T) graphSource {
	return graphSource{
		commit: func(context.Context, int64, int64) ([]store.BlueprintCommitItem, error) {
			return nil, store.ErrNotFound
		},
		version: func(_ context.Context, _, id int64) (*store.BlueprintVersion, error) {
			t.Fatalf("asked for version id %d of a commit that is gone", id)
			return nil, nil
		},
		versionOf: func(context.Context, int64, int64, int) (*store.BlueprintVersion, error) {
			return nil, store.ErrNotFound
		},
	}
}

func aliceSnapshot() material.Snapshot {
	return material.Snapshot{V: 1, Event: "message",
		Chat: material.Chat{ID: -1001234567890, Type: "supergroup", Title: "测试群", Username: new("mygroup")},
		Message: &material.Message{ID: 5, Date: 1765787400, From: &material.Person{ID: 42, Name: "Alice", Username: new("alice")}, Text: "看这个",
			Reply: &material.Message{ID: 3, Date: 1765787300, From: &material.Person{ID: 77, Name: "Bobby", Username: new("bobby")}, Text: "买币找 @bobby"}},
	}
}

func step(id, kind string) records.Step {
	return records.Step{NodeID: id, Kind: kind, Name: id, Status: "ok"}
}

func exportTrace(t *testing.T, src graphSource, redaction []string, tr records.Trace) string {
	t.Helper()
	l := newLinerWith(src)
	l.redaction = &redaction
	l.group = groupInfo{ChatID: -1001234567890, Title: "测试群", Username: new("mygroup")}
	rec := store.ExecutionRecord{ID: 1, CreatedAt: time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC), GroupID: 12, CommitID: 42, Event: "message"}
	ln, err := l.line(t.Context(), rec, tr)
	if err != nil {
		t.Fatalf("line: %v", err)
	}
	b, err := json.Marshal(ln)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mainFrameJSON(t *testing.T, line string) string {
	t.Helper()
	var doc struct {
		Trace struct {
			Main json.RawMessage `json:"main"`
		} `json:"trace"`
	}
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		t.Fatal(err)
	}
	return string(doc.Trace.Main)
}

func TestExportLineWithoutAnyGraphStillClassifiesEvtInputAndRunReads(t *testing.T) {
	c1 := step("c1", "condition")
	c1.Condition = &records.ConditionStep{Reads: []records.Read{
		{Path: "evt.sender.name", Value: "Alice"},
		{Path: "evt.sender.id", Value: float64(42)},
		{Path: "run.at", Value: float64(1765787400)},
		{Path: "d1.ad", Value: "Alice leak"},
	}}
	d1 := step("d1", "decision")
	d1.Inputs = map[string]records.StepInput{"material": {Ref: "evt", Got: records.InputGot{Snapshot: "message"}}}
	d1.Decision = &records.DecisionStep{Requests: 1, Answers: map[string]records.Answer{"ad": {Yes: new(true)}}}
	c2 := step("c2", "condition")
	c2.Condition = &records.ConditionStep{Reads: []records.Read{
		{Path: "input.who.name", Value: "Alice"},
		{Path: "input.hint", Value: "问 Alice"},
		{Path: "d2.flood", Value: "Alice leak"},
	}}
	k1 := step("k1", "call_blueprint")
	k1.Inputs = map[string]records.StepInput{
		"who":  {Ref: "evt.sender", Got: records.InputGot{Snapshot: "sender"}},
		"hint": {Const: json.RawMessage(`"问 Alice"`), Got: records.InputGot{Value: "问 Alice"}},
	}
	k1.Call = &records.Call{End: "returned", Frame: &records.Frame{
		Blueprint: records.FrameBlueprint{ID: 9, Key: "k3f9a2", Name: "子", Version: 2},
		Inputs:    map[string]records.InputGot{"who": {Snapshot: "sender"}, "hint": {Value: "问 Alice"}},
		Steps:     []records.Step{c2},
	}}
	tr := records.Trace{V: 4, Task: "t", GroupID: 12, Commit: new(int64(42)), Event: "message", Snapshot: aliceSnapshot(),
		Main: records.Frame{Blueprint: records.FrameBlueprint{ID: 7, Key: "main", Name: "主", Version: 3}, Steps: []records.Step{c1, d1, k1}}}

	got := exportTrace(t, noGraphs(t), []string{"names", "user_ids"}, tr)

	const z = `"started_at":"0001-01-01T00:00:00Z","duration_ms":0,"status":"ok","port":null`
	want := `{"blueprint":{"id":7,"key":"main","name":"主","version":3},"steps":[` +
		`{"node_id":"c1","kind":"condition","name":"c1",` + z + `,"condition":{"expr":"","result":null,"reads":[` +
		`{"path":"evt.sender.name","nil":false,"value":"user_1"},{"path":"evt.sender.id","nil":false,"value":1},` +
		`{"path":"run.at","nil":false,"value":1765787400},{"path":"d1.ad","nil":false}]}},` +
		`{"node_id":"d1","kind":"decision","name":"d1",` + z + `,"decision":{"requests":1,"material":null,"answers":{"ad":{"yes":true}},"missing":null,"images":null,"questions":null},` +
		`"inputs":{"material":{"ref":"evt","got":{"snapshot":"message"}}}},` +
		`{"node_id":"k1","kind":"call_blueprint","name":"k1",` + z + `,"inputs":{"hint":{"const":"问 user_1","got":{"value":"问 user_1"}},"who":{"ref":"evt.sender","got":{"snapshot":"sender"}}},` +
		`"call":{"end":"returned","frame":{"blueprint":{"id":9,"key":"k3f9a2","name":"子","version":2},"inputs":{"hint":{"value":"问 user_1"},"who":{"snapshot":"sender"}},"steps":[` +
		`{"node_id":"c2","kind":"condition","name":"c2",` + z + `,"condition":{"expr":"","result":null,"reads":[` +
		`{"path":"input.who.name","nil":false,"value":"user_1"},{"path":"input.hint","nil":false,"value":"问 user_1"},{"path":"d2.flood","nil":false}]}}]}}}]}`
	if m := mainFrameJSON(t, got); m != want {
		t.Fatalf("trace.main differs\n got: %s\nwant: %s", m, want)
	}
	assertAbsent(t, got, []string{"Alice", "alice", "leak", `"id":42`, `"value":42`})
}

func decisionMaterial(t *testing.T, line string) string {
	t.Helper()
	var doc struct {
		Trace struct {
			Main struct {
				Steps []struct {
					Decision struct {
						Material json.RawMessage `json:"material"`
					} `json:"decision"`
				} `json:"steps"`
			} `json:"main"`
		} `json:"trace"`
	}
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Trace.Main.Steps) != 1 {
		t.Fatalf("main has %d steps, want 1", len(doc.Trace.Main.Steps))
	}
	return string(doc.Trace.Main.Steps[0].Decision.Material)
}

// The snapshot is redacted first, so Alice (the message's sender) is user_1 and Bobby (the sender of
// the message it replies to) is user_2.
func TestDecisionMaterialAliasesTheSenderOfItsSubject(t *testing.T) {
	cases := []struct {
		name     string
		inputs   map[string]records.StepInput
		material string
		want     string
	}{
		{"material about evt is the event message's sender",
			map[string]records.StepInput{"material": {Ref: "evt", Got: records.InputGot{Snapshot: "message"}}},
			`{"sender":{"name":"Alice","username":"alice","is_bot":false,"is_premium":false},"message":[{"type":"text","text":"看这个"}]}`,
			`{"sender":{"name":"user_1","username":"user_1","is_bot":false,"is_premium":false},"message":[{"type":"text","text":"看这个"}]}`},
		{"material about evt.reply_message is the replied-to message's sender",
			map[string]records.StepInput{"material": {Ref: "evt.reply_message", Got: records.InputGot{Snapshot: "reply_message"}}},
			`{"sender":{"name":"Bobby","username":"bobby","is_bot":false,"is_premium":false},"message":[{"type":"text","text":"买币找 @bobby"}]}`,
			`{"sender":{"name":"user_2","username":"user_2","is_bot":false,"is_premium":false},"message":[{"type":"text","text":"买币找 @user_2"}]}`},
		// No identity is known, but the username is still a username (record-export format §4.5:
		// names in material are `names`), so it must not stay raw.
		{"material with no recorded input still has its names replaced",
			nil,
			`{"sender":{"name":"Bobby","username":"bobby","is_bot":false,"is_premium":false},"message":[{"type":"text","text":"买币找 @bobby"}]}`,
			`{"sender":{"name":"user_2","username":"user_2","is_bot":false,"is_premium":false},"message":[{"type":"text","text":"买币找 @user_2"}]}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d1 := step("d1", "decision")
			d1.Inputs = c.inputs
			d1.Decision = &records.DecisionStep{Requests: 1, Material: json.RawMessage(c.material)}
			tr := records.Trace{V: 4, Task: "t", GroupID: 12, Commit: new(int64(42)), Event: "message", Snapshot: aliceSnapshot(),
				Main: records.Frame{Blueprint: records.FrameBlueprint{ID: 7, Key: "main", Name: "主", Version: 3}, Steps: []records.Step{d1}}}
			got := exportTrace(t, noGraphs(t), []string{"names"}, tr)
			if m := decisionMaterial(t, got); m != c.want {
				t.Fatalf("material\n got: %s\nwant: %s", m, c.want)
			}
			assertAbsent(t, got, []string{"Alice", "alice", "Bobby", "bobby"})
		})
	}
}

// After a call returns (or is bypassed without entering a frame), the caller's steps are classified with the caller's graph and inputs again:
// d1 is the main blueprint's decision, and the main blueprint has no plain inputs.
func TestStepsAfterACallUseTheCallersGraphAndInputs(t *testing.T) {
	c2 := step("c2", "condition")
	c2.Condition = &records.ConditionStep{Reads: []records.Read{{Path: "d2.flood", Value: "Alice"}, {Path: "input.who.name", Value: "Alice"}}}
	k1 := step("k1", "call_blueprint")
	k1.Call = &records.Call{End: "returned", Frame: &records.Frame{
		Blueprint: records.FrameBlueprint{ID: 9, Key: "k3f9a2", Name: "子", Version: 2},
		Inputs:    map[string]records.InputGot{"who": {Snapshot: "sender"}},
		Steps:     []records.Step{c2},
	}}
	k2 := step("k2", "call_blueprint")
	k2.Call = &records.Call{End: "bypassed"}
	c3 := step("c3", "condition")
	c3.Condition = &records.ConditionStep{Reads: []records.Read{{Path: "d1.ad", Value: "Alice"}, {Path: "d2.flood", Value: "Alice"}, {Path: "input.who.name", Value: "Alice"}}}
	tr := records.Trace{V: 4, Task: "t", GroupID: 12, Commit: new(int64(42)), Event: "message", Snapshot: aliceSnapshot(),
		Main: records.Frame{Blueprint: records.FrameBlueprint{ID: 7, Key: "main", Name: "主", Version: 3}, Steps: []records.Step{k1, k2, c3}}}

	got := exportTrace(t, lineGraphs(t, false), []string{"names"}, tr)

	const z = `"started_at":"0001-01-01T00:00:00Z","duration_ms":0,"status":"ok","port":null`
	want := `{"blueprint":{"id":7,"key":"main","name":"主","version":3},"steps":[` +
		`{"node_id":"k1","kind":"call_blueprint","name":"k1",` + z + `,"call":{"end":"returned","frame":{"blueprint":{"id":9,"key":"k3f9a2","name":"子","version":2},"inputs":{"who":{"snapshot":"sender"}},"steps":[` +
		`{"node_id":"c2","kind":"condition","name":"c2",` + z + `,"condition":{"expr":"","result":null,"reads":[` +
		`{"path":"d2.flood","nil":false,"value":"user_1"},{"path":"input.who.name","nil":false,"value":"user_1"}]}}]}}},` +
		`{"node_id":"k2","kind":"call_blueprint","name":"k2",` + z + `,"call":{"end":"bypassed"}},` +
		`{"node_id":"c3","kind":"condition","name":"c3",` + z + `,"condition":{"expr":"","result":null,"reads":[` +
		`{"path":"d1.ad","nil":false,"value":"user_1"},{"path":"d2.flood","nil":false},{"path":"input.who.name","nil":false}]}}]}`
	if m := mainFrameJSON(t, got); m != want {
		t.Fatalf("trace.main differs\n got: %s\nwant: %s", m, want)
	}
}
