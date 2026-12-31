package exportpack

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
)

var lineGraph = `{"schema":` + strconv.Itoa(blueprint.GraphSchemaVersion) + `,"nodes":[` +
	`{"id":"d1","kind":"decision","ref":"d1","name":"广告判断","pos":[0,0],"config":{"questions":[` +
	`{"name":"ad","type":"yes_no","instructions":"Alice 发的是广告吗","yes":"是","no":"否","options":[]}]}}` +
	`],"edges":[]}`

var subGraph = `{"schema":` + strconv.Itoa(blueprint.GraphSchemaVersion) + `,"nodes":[` +
	`{"id":"d2","kind":"decision","ref":"d2","name":"刷屏判断","pos":[0,0],"config":{"questions":[` +
	`{"name":"flood","type":"yes_no","instructions":"Alice 在刷屏吗","yes":"是","no":"否","options":[]}]}}` +
	`],"edges":[]}`

func lineRecord() store.ExecutionRecord {
	return store.ExecutionRecord{ID: 1024, CreatedAt: time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC), GroupID: 12, CommitID: 42,
		Event: "message", Trigger: "auto", TaskID: "task_01"}
}

func lineTrace() records.Trace {
	t0 := time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC)
	return records.Trace{
		V: 4, Task: "task_01", GroupID: 12, Commit: new(int64(42)),
		Event: "message", Trigger: "auto", StartedAt: t0, DurationMS: 950, Outcome: "acted",
		Recorded:   []records.RecordedAt{{Blueprint: "main", Node: "r1"}, {Blueprint: "k3f9a2", Node: "r2"}},
		Labels:     []string{"广告", "测试群 专用"},
		ImageStore: &records.ImageStorage{Wanted: "stored", Actual: "metadata", Downgraded: true},
		Error:      &records.StepError{Category: "action", Reason: "dial tcp: refused"},
		Snapshot: material.Snapshot{
			V: 1, Event: "message",
			Chat: material.Chat{ID: -1001234567890, Type: "supergroup", Title: "测试群", Username: new("mygroup")},
			Message: &material.Message{
				ID: 5, Date: 1765787400,
				From: &material.Person{ID: 42, Name: "Alice", Username: new("alice")},
				Text: "😀 @alice 看 https://ex.com/p",
				Entities: []material.Entity{
					{Type: "mention", Offset: 3, Length: 6},
					{Type: "url", Offset: 12, Length: 16},
				},
			},
		},
		Profiles: []records.ProfileUse{{Kind: "sender", Target: "42", Source: "fetched", FetchedAt: t0.Add(-time.Minute), Status: "ok"}},
		Images: []records.ImageEntry{
			{ID: "img_1", Kind: "photo", Owner: "message", Media: new(0), FileID: "AgACfile", FileUniqueID: "AQADuniq",
				Width: new(100), Height: new(80), Bytes: new(int64(2048)), Key: new("AQADuniq"), Status: "ok", Stored: true},
			{ID: "img_2", Kind: "sender_avatar", Owner: "sender", FileID: "AgACava", FileUniqueID: "AQADava",
				Width: new(64), Height: new(64), Bytes: new(int64(512)), Key: new("AQADava"), Status: "ok", Stored: true},
		},
		KeptFor:  "90d",
		QueuedMS: new(int64(12)),
		Bot:      &records.TraceBot{ID: 9, OwnerTgID: new(int64(42))},
		Main: records.Frame{
			Blueprint: records.FrameBlueprint{ID: 7, Key: "main", Name: "测试群广告", Version: 3},
			Enrich:    &records.Enrichment{References: "on", PublicPages: "off", Images: "on", PersonalChannel: "not_granted"},
			Steps: []records.Step{
				{NodeID: "c1", Kind: "condition", Name: "含 Alice", StartedAt: t0.Add(time.Second), DurationMS: 1, Status: "ok", Port: new("true"),
					Condition: &records.ConditionStep{Expr: `evt.sender.name == "Alice"`, Result: new(true), Reads: []records.Read{
						{Path: "evt.sender.name", Value: "Alice"},
						{Path: "evt.sender.id", Value: float64(42)},
						{Path: "evt.message.links", Value: []any{"https://ex.com/p"}},
						{Path: "run.at", Value: float64(1765787400)},
						{Path: "x9.foo.bar", Value: "leak"},
						{Path: "input.hint", Value: "leak"},
					}}},
				{NodeID: "d1", Kind: "decision", Name: "广告判断", StartedAt: t0.Add(2 * time.Second), DurationMS: 700, Status: "ok", Port: new("out"),
					Inputs: map[string]records.StepInput{"material": {Ref: "evt", Got: records.InputGot{Snapshot: "message"}}},
					Decision: &records.DecisionStep{
						LLMUpstream: &records.LLMUpstreamRef{Kind: "platform", ID: 1, Name: "openai"}, Model: "gpt-x", KeyType: "platform",
						Requests: 1, InputTokens: new(int64(100)), OutputTokens: new(int64(20)),
						Material: json.RawMessage(`{"sender":{"name":"Alice","username":"alice","is_bot":false,"is_premium":false,"bio":"Alice 的简介"},` +
							`"message":[{"type":"text","text":"😀 @alice 看 https://ex.com/p"}],"extra":1}`),
						Response: json.RawMessage(`{"ad":"yes"}`), ResponseTruncated: true,
						Answers:      map[string]records.Answer{"ad": {Yes: new(true), Probability: new(0.9)}},
						Missing:      []records.Missing{{Kind: "sender_profile", Status: "failed"}},
						Images:       &records.DecisionImages{Sent: []records.SentImage{{Ref: "m1", Image: "img_1"}, {Ref: "s1", Image: "img_2"}}},
						Attempts:     []records.Attempt{{StartedAt: t0.Add(2 * time.Second), DurationMS: 700, Outcome: "ok", Requests: new(1)}},
						QuotaResetAt: new(t0.Add(24 * time.Hour)),
					}},
				{NodeID: "a1", Kind: "send_message", Name: "提醒", StartedAt: t0.Add(3 * time.Second), DurationMS: 50, Status: "ok",
					Action: &records.ActionStep{
						Action: "send_message", Result: "ok", Raw: "Bad Request: secret", Effective: "send_message",
						Target: &records.ActionTarget{ID: 42, Name: "Alice"}, MessageID: new(5),
						Text:  "@alice 的消息已删除 t.me/c/1234567890/5",
						Error: &records.ExprIssue{Code: "expr_maybe_nil", From: 0, To: 3, Param: "text", Detail: "secret detail"},
						Mentions: []records.ActionMention{
							{ID: 42, Name: "Alice", Username: "alice", Source: "event"},
							{ID: 7, Name: "Bob", Source: "admins"},
						},
						ReplyTo: new(5), DeleteAfter: new(60),
						Recipients: []records.ActionRecipient{{ID: 7, Name: "Bob", Result: "ok", Text: "secret dm"}},
					}},
				{NodeID: "l1", Kind: "add_labels", Name: "标记", StartedAt: t0.Add(4 * time.Second), Status: "ok",
					Labels: &records.StepLabels{Added: []string{"测试群 专用"}, Dropped: []string{}}},
				{NodeID: "k1", Kind: "call_blueprint", Name: "查 Alice", StartedAt: t0.Add(5 * time.Second), DurationMS: 200, Status: "ok", Port: new("out"),
					Inputs: map[string]records.StepInput{
						"who":  {Ref: "evt.sender", Got: records.InputGot{Snapshot: "sender"}},
						"hint": {Const: json.RawMessage(`"问 Alice"`), Got: records.InputGot{Value: "问 Alice"}},
						"n":    {Const: json.RawMessage(`3`), Got: records.InputGot{Value: float64(3)}},
						"obj":  {Const: json.RawMessage(`{"a":"leak"}`), Got: records.InputGot{Value: map[string]any{"a": "leak"}}},
					},
					Call: &records.Call{End: "returned", Frame: &records.Frame{
						Blueprint: records.FrameBlueprint{ID: 9, Key: "k3f9a2", Name: "Alice 检测", Version: 2},
						Inputs: map[string]records.InputGot{
							"who":  {Snapshot: "sender"},
							"hint": {Value: "问 Alice"},
							"n":    {Value: float64(3)},
							"obj":  {Value: map[string]any{"a": "leak"}},
						},
						Enrich: &records.Enrichment{References: "off", PublicPages: "off", Images: "off", PersonalChannel: "off"},
						Steps: []records.Step{
							{NodeID: "c2", Kind: "condition", Name: "Alice 有提示", StartedAt: t0.Add(6 * time.Second), DurationMS: 1, Status: "ok", Port: new("true"),
								Inputs: map[string]records.StepInput{
									"x": {Ref: "input.hint", Got: records.InputGot{Value: "问 Alice"}},
									"y": {Ref: "evt.sender", Got: records.InputGot{Value: "Alice"}},
								},
								Condition: &records.ConditionStep{Expr: `input.who.name == "Alice"`, Result: new(true), Reads: []records.Read{
									{Path: "input.who.name", Value: "Alice"},
									{Path: "input.who.id", Value: float64(42)},
									{Path: "input.hint", Value: "问 Alice"},
									{Path: "input.nope", Value: "leak"},
									{Path: "d1.ad", Value: "leak"},
									{Path: "d2.flood", Value: "Alice"},
								}}},
							{NodeID: "d2", Kind: "decision", Name: "刷屏判断", StartedAt: t0.Add(7 * time.Second), DurationMS: 100, Status: "ok", Port: new("out"),
								Inputs:   map[string]records.StepInput{"material": {Ref: "evt.message", Got: records.InputGot{Snapshot: "message"}}},
								Decision: &records.DecisionStep{Requests: 1, Answers: map[string]records.Answer{"flood": {Yes: new(false)}}}},
						},
					}}},
				{NodeID: "z1", Kind: "legacy_kind", Name: "旧 Alice 节点", StartedAt: t0.Add(8 * time.Second), DurationMS: 3, Status: "skipped"},
			},
		},
	}
}

const plainLine = `{"id":1024,"created_at":"2026-12-15T08:30:00Z","event":"message","edited":false,"blueprint":{"id":7,"name":"测试群广告","version":3},"labels":["广告","测试群 专用"],"images":[]` +
	`,"trace":{"task":"task_01","group_id":12,"commit":42,"event":"message","trigger":"auto","edited":false,"edit_date":null,"started_at":"2026-12-15T08:30:00Z","duration_ms":950,"outcome":"acted","recorded":[{"blueprint":"main","node":"r1"},{"blueprint":"k3f9a2","node":"r2"}],"labels":["广告","测试群 专用"],"image_store":{"wanted":"stored","actual":"metadata","downgraded":true},"error":{"category":"action","reason":"other"}` +
	`,"snapshot":{"v":1,"event":"message","chat":{"id":-1001234567890,"type":"supergroup","title":"测试群","username":"mygroup"},"message":{"id":5,"date":1765787400,"edit_date":0,"from":{"id":42,"name":"Alice","username":"alice","is_bot":false,"is_premium":false},"sender_chat":null,"is_automatic_forward":false,"text":"😀 @alice 看 https://ex.com/p","entities":[{"type":"mention","offset":3,"length":6},{"type":"url","offset":12,"length":16}],"caption":null,"caption_entities":null,"media":null,"buttons":null,"forward_origin":null,"via_bot":null,"quote":null,"reply":null}}` +
	`,"profiles":[{"kind":"sender","target":"42","source":"fetched","fetched_at":"2026-12-15T08:29:00Z","status":"ok"}],"images":[{"id":"img_1","kind":"photo","owner":"message","media":0,"file_id":"AgACfile","file_unique_id":"AQADuniq","width":100,"height":80,"bytes":2048,"key":"AQADuniq","status":"ok","file":null},{"id":"img_2","kind":"sender_avatar","owner":"sender","file_id":"AgACava","file_unique_id":"AQADava","width":64,"height":64,"bytes":512,"key":"AQADava","status":"ok","file":null}],"queued_ms":12,"bot":{"id":9,"owner_tg_id":42}` +
	`,"main":{"blueprint":{"id":7,"key":"main","name":"测试群广告","version":3},"enrich":{"references":"on","public_pages":"off","images":"on","personal_channel":"not_granted"},"steps":[` +
	`{"node_id":"c1","kind":"condition","name":"含 Alice","started_at":"2026-12-15T08:30:01Z","duration_ms":1,"status":"ok","port":"true","condition":{"expr":"evt.sender.name == \"Alice\"","result":true,"reads":[{"path":"evt.sender.name","nil":false,"value":"Alice"},{"path":"evt.sender.id","nil":false,"value":42},{"path":"evt.message.links","nil":false,"value":["https://ex.com/p"]},{"path":"run.at","nil":false,"value":1765787400},{"path":"x9.foo.bar","nil":false},{"path":"input.hint","nil":false}]}},` +
	`{"node_id":"d1","kind":"decision","name":"广告判断","started_at":"2026-12-15T08:30:02Z","duration_ms":700,"status":"ok","port":"out","decision":{"requests":1,"material":{"sender":{"name":"Alice","username":"alice","is_bot":false,"is_premium":false,"bio":"Alice 的简介"},"message":[{"type":"text","text":"😀 @alice 看 https://ex.com/p"}]},"answers":{"ad":{"yes":true,"probability":0.9}},"missing":[{"kind":"sender_profile","status":"failed"}],"images":{"sent":[{"ref":"m1","image":"img_1"},{"ref":"s1","image":"img_2"}],"reason":""},"attempts":[{"started_at":"2026-12-15T08:30:02Z","duration_ms":700,"outcome":"ok","requests":1}],"questions":[{"id":"ad","type":"yes_no","instructions":"Alice 发的是广告吗","yes":"是","no":"否","options":[]}]},"inputs":{"material":{"ref":"evt","got":{"snapshot":"message"}}}},` +
	`{"node_id":"a1","kind":"send_message","name":"提醒","started_at":"2026-12-15T08:30:03Z","duration_ms":50,"status":"ok","port":null,"action":{"action":"send_message","result":"ok","reason":"","effective":"send_message","target":{"id":42,"name":"Alice","channel":false},"message_id":5,"seconds":null,"text":"@alice 的消息已删除 t.me/c/1234567890/5","truncated":false,"reads":null,"error":{"code":"expr_maybe_nil","from":0,"to":3,"param":"text"},"mentions":[{"id":42,"name":"Alice","username":"alice"}],"reply_to":5,"delete_after":60}},` +
	`{"node_id":"l1","kind":"add_labels","name":"标记","started_at":"2026-12-15T08:30:04Z","duration_ms":0,"status":"ok","port":null,"labels":{"added":["测试群 专用"],"dropped":[]}},` +
	`{"node_id":"k1","kind":"call_blueprint","name":"查 Alice","started_at":"2026-12-15T08:30:05Z","duration_ms":200,"status":"ok","port":"out","inputs":{"hint":{"const":"问 Alice","got":{"value":"问 Alice"}},"n":{"const":3,"got":{"value":3}},"obj":{"got":{}},"who":{"ref":"evt.sender","got":{"snapshot":"sender"}}},"call":{"end":"returned","frame":{"blueprint":{"id":9,"key":"k3f9a2","name":"Alice 检测","version":2},"inputs":{"hint":{"value":"问 Alice"},"n":{"value":3},"obj":{},"who":{"snapshot":"sender"}},"enrich":{"references":"off","public_pages":"off","images":"off","personal_channel":"off"},"steps":[` +
	`{"node_id":"c2","kind":"condition","name":"Alice 有提示","started_at":"2026-12-15T08:30:06Z","duration_ms":1,"status":"ok","port":"true","condition":{"expr":"input.who.name == \"Alice\"","result":true,"reads":[{"path":"input.who.name","nil":false,"value":"Alice"},{"path":"input.who.id","nil":false,"value":42},{"path":"input.hint","nil":false,"value":"问 Alice"},{"path":"input.nope","nil":false},{"path":"d1.ad","nil":false},{"path":"d2.flood","nil":false,"value":"Alice"}]},"inputs":{"x":{"ref":"input.hint","got":{"value":"问 Alice"}},"y":{"ref":"evt.sender","got":{}}}},` +
	`{"node_id":"d2","kind":"decision","name":"刷屏判断","started_at":"2026-12-15T08:30:07Z","duration_ms":100,"status":"ok","port":"out","decision":{"requests":1,"material":null,"answers":{"flood":{"yes":false}},"missing":null,"images":null,"questions":[{"id":"flood","type":"yes_no","instructions":"Alice 在刷屏吗","yes":"是","no":"否","options":[]}]},"inputs":{"material":{"ref":"evt.message","got":{"snapshot":"message"}}}}]}}},` +
	`{"node_id":"z1","kind":"legacy_kind","name":"旧 Alice 节点","status":"skipped"}]}}}`

const redactedLine = `{"id":1024,"created_at":"2026-12-15T08:30:00Z","event":"message","edited":false,"blueprint":{"id":7,"name":"group_1广告","version":3},"labels":["广告","group_1 专用"],"images":[]` +
	`,"trace":{"task":"task_01","group_id":1,"commit":42,"event":"message","trigger":"auto","edited":false,"edit_date":null,"started_at":"2026-12-15T08:30:00Z","duration_ms":950,"outcome":"acted","recorded":[{"blueprint":"main","node":"r1"},{"blueprint":"k3f9a2","node":"r2"}],"labels":["广告","group_1 专用"],"image_store":{"wanted":"stored","actual":"metadata","downgraded":true},"error":{"category":"action","reason":"other"}` +
	`,"snapshot":{"v":1,"event":"message","chat":{"id":1,"type":"supergroup","title":"group_1","username":"group_1"},"message":{"id":1,"date":1765787400,"edit_date":0,"from":{"id":1,"name":"user_1","username":"user_1","is_bot":false,"is_premium":false},"sender_chat":null,"is_automatic_forward":false,"text":"😀 @user_1 看 https://link.invalid/1","entities":[{"type":"mention","offset":3,"length":7},{"type":"url","offset":13,"length":22}],"caption":null,"caption_entities":null,"media":null,"buttons":null,"forward_origin":null,"via_bot":null,"quote":null,"reply":null}}` +
	`,"profiles":[],"images":[{"id":"img_1","kind":"photo","owner":"message","media":0,"width":100,"height":80,"bytes":2048,"status":"ok","file":null}],"queued_ms":12,"bot":{"id":9}` +
	`,"main":{"blueprint":{"id":7,"key":"main","name":"group_1广告","version":3},"enrich":{"references":"on","public_pages":"off","images":"on","personal_channel":"not_granted"},"steps":[` +
	`{"node_id":"c1","kind":"condition","name":"含 user_1","started_at":"2026-12-15T08:30:01Z","duration_ms":1,"status":"ok","port":"true","condition":{"expr":"evt.sender.name == \"user_1\"","result":true,"reads":[{"path":"evt.sender.name","nil":false,"value":"user_1"},{"path":"evt.sender.id","nil":false,"value":1},{"path":"evt.message.links","nil":false,"value":["https://link.invalid/1"]},{"path":"run.at","nil":false,"value":1765787400},{"path":"x9.foo.bar","nil":false},{"path":"input.hint","nil":false}]}},` +
	`{"node_id":"d1","kind":"decision","name":"广告判断","started_at":"2026-12-15T08:30:02Z","duration_ms":700,"status":"ok","port":"out","decision":{"requests":1,"material":{"sender":{"name":"user_1","username":"user_1","is_bot":false,"is_premium":false},"message":[{"type":"text","text":"😀 @user_1 看 https://link.invalid/1"}]},"answers":{"ad":{"yes":true,"probability":0.9}},"missing":[{"kind":"sender_profile","status":"failed"}],"images":{"sent":[{"ref":"m1","image":"img_1"}],"reason":""},"attempts":[{"started_at":"2026-12-15T08:30:02Z","duration_ms":700,"outcome":"ok","requests":1}],"questions":[{"id":"ad","type":"yes_no","instructions":"user_1 发的是广告吗","yes":"是","no":"否","options":[]}]},"inputs":{"material":{"ref":"evt","got":{"snapshot":"message"}}}},` +
	`{"node_id":"a1","kind":"send_message","name":"提醒","started_at":"2026-12-15T08:30:03Z","duration_ms":50,"status":"ok","port":null,"action":{"action":"send_message","result":"ok","reason":"","effective":"send_message","target":{"id":1,"name":"user_1","channel":false},"message_id":1,"seconds":null,"text":"@user_1 的消息已删除 t.me/c/1/5","truncated":false,"reads":null,"error":{"code":"expr_maybe_nil","from":0,"to":3,"param":"text"},"mentions":[{"id":1,"name":"user_1","username":"user_1"}],"reply_to":1,"delete_after":60}},` +
	`{"node_id":"l1","kind":"add_labels","name":"标记","started_at":"2026-12-15T08:30:04Z","duration_ms":0,"status":"ok","port":null,"labels":{"added":["group_1 专用"],"dropped":[]}},` +
	`{"node_id":"k1","kind":"call_blueprint","name":"查 user_1","started_at":"2026-12-15T08:30:05Z","duration_ms":200,"status":"ok","port":"out","inputs":{"hint":{"const":"问 user_1","got":{"value":"问 user_1"}},"n":{"const":3,"got":{"value":3}},"obj":{"got":{}},"who":{"ref":"evt.sender","got":{"snapshot":"sender"}}},"call":{"end":"returned","frame":{"blueprint":{"id":9,"key":"k3f9a2","name":"user_1 检测","version":2},"inputs":{"hint":{"value":"问 user_1"},"n":{"value":3},"obj":{},"who":{"snapshot":"sender"}},"enrich":{"references":"off","public_pages":"off","images":"off","personal_channel":"off"},"steps":[` +
	`{"node_id":"c2","kind":"condition","name":"user_1 有提示","started_at":"2026-12-15T08:30:06Z","duration_ms":1,"status":"ok","port":"true","condition":{"expr":"input.who.name == \"user_1\"","result":true,"reads":[{"path":"input.who.name","nil":false,"value":"user_1"},{"path":"input.who.id","nil":false,"value":1},{"path":"input.hint","nil":false,"value":"问 user_1"},{"path":"input.nope","nil":false},{"path":"d1.ad","nil":false},{"path":"d2.flood","nil":false,"value":"user_1"}]},"inputs":{"x":{"ref":"input.hint","got":{"value":"问 user_1"}},"y":{"ref":"evt.sender","got":{}}}},` +
	`{"node_id":"d2","kind":"decision","name":"刷屏判断","started_at":"2026-12-15T08:30:07Z","duration_ms":100,"status":"ok","port":"out","decision":{"requests":1,"material":null,"answers":{"flood":{"yes":false}},"missing":null,"images":null,"questions":[{"id":"flood","type":"yes_no","instructions":"user_1 在刷屏吗","yes":"是","no":"否","options":[]}]},"inputs":{"material":{"ref":"evt.message","got":{"snapshot":"message"}}}}]}}},` +
	`{"node_id":"z1","kind":"legacy_kind","name":"旧 user_1 节点","status":"skipped"}]}}}`

func lineGraphs(t *testing.T, commitGone bool) graphSource {
	versions := map[int64]string{70: lineGraph, 90: subGraph}
	return graphSource{
		commit: func(_ context.Context, groupID, id int64) ([]store.BlueprintCommitItem, error) {
			if groupID != 12 || id != 42 {
				t.Fatalf("asked for commit %d of group %d, want commit 42 of group 12", id, groupID)
			}
			if commitGone {
				return nil, store.ErrNotFound
			}
			return []store.BlueprintCommitItem{{CommitID: 42, BlueprintID: 7, VersionID: 70}, {CommitID: 42, BlueprintID: 9, VersionID: 90}}, nil
		},
		version: func(_ context.Context, groupID, id int64) (*store.BlueprintVersion, error) {
			if commitGone || groupID != 12 || versions[id] == "" {
				t.Fatalf("asked for version id %d of group %d", id, groupID)
			}
			return &store.BlueprintVersion{ID: id, BlueprintID: id / 10, Graph: versions[id]}, nil
		},
		versionOf: func(_ context.Context, groupID, blueprintID int64, version int) (*store.BlueprintVersion, error) {
			want := map[int64]int{7: 3, 9: 2}
			if !commitGone || groupID != 12 || want[blueprintID] != version {
				t.Fatalf("asked for version %d of blueprint %d in group %d", version, blueprintID, groupID)
			}
			return &store.BlueprintVersion{BlueprintID: blueprintID, Version: version, Graph: versions[blueprintID*10]}, nil
		},
	}
}

// Values lineTrace puts only in fields that are always dropped, or that cannot be classified; none
// may reach any export line.
var alwaysDropped = []string{
	"leak", "secret", "Bob", "openai", "gpt-x", "dial tcp", "90d", `"ad":"yes"`, "extra",
	"llm_upstream", "input_tokens", "quota_reset_at", "response", "recipients", "raw", "detail", "kept_for",
	"stopped_folder", "facts", "held", "blueprint_id", "version_id",
}

// The raw identities in lineTrace: with every redaction option on, none may appear.
var rawIdentities = []string{
	"Alice", "alice", "测试群", "mygroup", "1234567890", "ex.com", "简介",
	"AgACfile", "AQADuniq", "AgACava", "AQADava",
	`"id":42`, `"value":42`, `"owner_tg_id":42`, `"target":"42"`,
}

func assertAbsent(t *testing.T, got string, markers []string) {
	t.Helper()
	for _, m := range markers {
		if strings.Contains(got, m) {
			t.Errorf("export line contains %q", m)
		}
	}
}

func TestExportLine(t *testing.T) {
	cases := []struct {
		name       string
		redaction  *[]string
		commitGone bool
		want       string
		absent     []string
	}{
		{"without redaction every kept field is copied as is and dropped fields are absent", nil, false, plainLine, alwaysDropped},
		{"with every redaction option identities, links and profiles are replaced or removed",
			&[]string{"group", "user_ids", "names", "profiles", "contacts", "links"}, false, redactedLine, append(slices.Clone(alwaysDropped), rawIdentities...)},
		{"a commit removed by GC falls back to each frame's version number", nil, true, plainLine, alwaysDropped},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := newLinerWith(lineGraphs(t, c.commitGone))
			l.redaction = c.redaction
			l.group = groupInfo{ChatID: -1001234567890, Title: "测试群", Username: new("mygroup")}
			ln, err := l.line(t.Context(), lineRecord(), lineTrace())
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(ln)
			if err != nil {
				t.Fatal(err)
			}
			assertAbsent(t, string(got), c.absent)
			if string(got) != c.want {
				t.Fatalf("line differs\n got: %s\nwant: %s", got, c.want)
			}
		})
	}
}
