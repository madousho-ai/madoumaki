//go:build integration

package blueprint_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

func findStep(t *testing.T, tr records.Trace, kind string) records.Step {
	t.Helper()
	for _, s := range tr.Main.Steps {
		if s.Kind == kind {
			return s
		}
	}
	t.Fatalf("no %s step in %v", kind, stepKinds(tr))
	return records.Step{}
}

func port(s records.Step) any { return deref(s.Port) }

var unauthorized = fakellm.Step{Status: http.StatusUnauthorized, Body: `{"error":{"code":"unauthorized","message":"bad key"}}`}

// BP-12 条件分叉：d1.money.prob >= 0.5 为真才打标签并记录。
func TestBP12_ConditionBranch(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, f.money().Ref("d1"), bp.Condition("d1.money.prob >= 0.5"), bp.AddLabels("疑似"), bp.Record()))

	// Jev numbers questions on the wire: money is q1.
	f.LLM.SetAnswers(map[string]string{"q1": "0.2"})
	f.say(user(memberID, "Dee"), "low")
	f.Settle(t)
	if n, d := f.recordCount(t), f.decisions(); n != 0 || d != 1 {
		t.Fatalf("prob 0.2: records %d decisions %d, want 0 and 1", n, d)
	}

	f.LLM.SetAnswers(map[string]string{"q1": "0.8"})
	f.say(user(memberID, "Dee"), "high")
	d := f.waitRecord(t, 1)
	if !slices.Equal(d.Labels, []string{"疑似"}) {
		t.Fatalf("labels %v, want [疑似]", d.Labels)
	}
	c := findStep(t, d.Trace, "condition").Condition
	wantReads := []records.Read{{Path: "d1.money.prob", Value: 0.8}}
	if c == nil || c.Result == nil || !*c.Result || !reflect.DeepEqual(c.Reads, wantReads) {
		t.Fatalf("condition step %+v, want result true and reads %+v", c, wantReads)
	}
	f.Settle(t)
	if n := f.recordCount(t); n != 1 {
		t.Fatalf("%d records, want 1", n)
	}
}

// BP-13 没走到的决策节点不调用上游。
func TestBP13_UnreachedDecisionCostsNothing(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message,
		bp.Condition(`evt.message.text == "是"`).Else(bp.Decision(f.upstream(), bp.YesNo("money", "钱")).Ref("d2")),
		bp.AddLabels("走是"),
	))
	id := f.debug(t)

	f.say(user(memberID, "Dee"), "是")
	yes := f.waitTraces(t, id, 1).Items[0]
	f.Settle(t)
	if d := f.decisions(); d != 0 {
		t.Fatalf("yes branch: fakellm got %d requests, want 0", d)
	}
	if got := stepKinds(f.trace(t, id, yes.ID).Trace); !slices.Equal(got, []string{"event_source", "condition", "add_labels"}) {
		t.Fatalf("yes branch steps %v", got)
	}

	f.say(user(memberID, "Dee"), "否")
	p := f.waitTraces(t, id, 2)
	f.Settle(t)
	if d := f.decisions(); d != 1 {
		t.Fatalf("no branch: fakellm got %d requests in total, want 1", d)
	}
	if got := stepKinds(f.trace(t, id, p.Items[0].ID).Trace); !slices.Equal(got, []string{"event_source", "condition", "decision"}) {
		t.Fatalf("no branch steps %v", got)
	}
}

// BP-14 经过记录节点之后失败仍写记录，记录前失败不写；两种都留一条临时执行日志。
func TestBP14_FailureAfterRecordStillRecords(t *testing.T) {
	t.Parallel()
	t.Run("记录之后失败", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.Record().Name("记录"), f.money().Ref("d1").Name("金钱")))
		id := bp.MainID(t, f, f.Group.ID)
		f.LLM.Script(unauthorized)
		f.say(user(memberID, "Dee"), "boom")
		d := f.waitRecord(t, 1)
		f.Settle(t)
		want := &records.FailedSummary{Blueprint: "main", Node: "金钱", Category: runner.CategoryUpstream, Reason: "invalid_key"}
		if !reflect.DeepEqual(d.Summary.Failed, want) {
			t.Fatalf("summary.failed %+v, want %+v", d.Summary.Failed, want)
		}
		p := f.traces(t, id)
		if n := f.recordCount(t); n != 1 || p.Total != 1 || !p.Items[0].Recorded || p.Items[0].Outcome != records.OutcomeFailed {
			t.Fatalf("records %d traces %+v, want 1 record and 1 failed recorded trace", n, p)
		}
	})
	t.Run("记录之前失败", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, f.money().Ref("d1"), bp.Record()))
		id := bp.MainID(t, f, f.Group.ID)
		f.LLM.Script(unauthorized)
		f.say(user(memberID, "Dee"), "boom")
		f.waitTraces(t, id, 1)
		f.Settle(t)
		p := f.traces(t, id)
		if n := f.recordCount(t); n != 0 || p.Total != 1 || p.Items[0].Recorded || p.Items[0].Outcome != records.OutcomeFailed {
			t.Fatalf("records %d traces %+v, want 0 records and 1 failed trace", n, p)
		}
	})
}

const fixedChat = int64(-1001234567890)

func replyTo(f *fixture, origID int, origFrom *models.User, origText string) *models.Message {
	fg, _ := f.TG.Group(f.Group.ChatID)
	return &models.Message{ID: origID, Date: int(time.Now().Unix()) - 30, From: origFrom, Text: origText,
		Chat: models.Chat{ID: f.Group.ChatID, Type: models.ChatTypeSupergroup, Title: fg.Title}}
}

// BP-15 判断被回复的消息；记录节点以被回复的消息为主体（44e8064）。
func TestBP15_ReplyMessage(t *testing.T) {
	t.Parallel()
	t.Run("决策读被回复的消息", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, f.money().Ref("d1").Input("material", "evt.reply_message"), bp.Record()))
		id := bp.MainID(t, f, f.Group.ID)
		orig := nextMsgID()
		f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: nextMsgID(), From: user(memberID, "Dee"), Text: "回复文本",
			ReplyToMessage: replyTo(f, orig, user(otherID, "Ann"), "原消息文本")})
		f.WaitRecords(t, f.Group.ID, 1, waitFor)
		reqs := f.LLM.Requests()
		if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), "原消息文本") || strings.Contains(string(reqs[0].Body), "回复文本") {
			t.Fatalf("fakellm got %d requests; the material must carry the replied-to text only: %s", len(reqs), reqs[0].Body)
		}

		f.say(user(memberID, "Dee"), "不是回复")
		s := f.waitTraces(t, id, 1).Items[0]
		f.Settle(t)
		want := &records.StepError{Category: runner.CategoryNilInput, Reason: "material"}
		if s.FailedNode == nil || *s.FailedNode != "d1" || !reflect.DeepEqual(s.Error, want) {
			t.Fatalf("non-reply trace failed_node %v error %+v, want d1 nil_input/material", deref(s.FailedNode), s.Error)
		}
		if d := f.decisions(); d != 1 {
			t.Fatalf("fakellm got %d requests in total, want 1", d)
		}
	})
	t.Run("记录被回复的消息", func(t *testing.T) {
		t.Parallel()
		f := start(t, func(s *setup) { s.group.ChatID = fixedChat })
		bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.Record().Input("subject", "evt.reply_message")))
		orig := nextMsgID()
		f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: nextMsgID(), From: user(memberID, "Dee"), Text: "回复文本",
			ReplyToMessage: replyTo(f, orig, &models.User{ID: otherID, FirstName: "Ann", Username: "ann"}, "原消息文本")})
		d := f.waitRecord(t, 1)
		link := "https://t.me/c/1234567890/" + itoa(orig)
		wantSubject := &records.Subject{Name: "Ann", Username: new("ann")}
		if d.Summary.Excerpt != "原消息文本" || !reflect.DeepEqual(d.Summary.Subject, wantSubject) || d.Summary.Link == nil || *d.Summary.Link != link || d.Trace.Subject != "reply" {
			t.Fatalf("record excerpt %q subject %+v link %v trace.subject %q, want 原消息文本, %+v, %s, reply",
				d.Summary.Excerpt, d.Summary.Subject, deref(d.Summary.Link), d.Trace.Subject, wantSubject, link)
		}
	})
}

// BP-16 匿名群管理员不会变成动作目标。
func TestBP16_AnonymousAdminIsNoTarget(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.Kick().Ref("k1")))
	id := bp.MainID(t, f, f.Group.ID)
	fg, _ := f.TG.Group(f.Group.ChatID)
	f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: nextMsgID(), Text: "匿名发言",
		From:       &models.User{ID: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"},
		SenderChat: &models.Chat{ID: f.Group.ChatID, Type: models.ChatTypeSupergroup, Title: fg.Title}})
	s := f.waitTraces(t, id, 1).Items[0]
	f.Settle(t)
	want := &records.StepError{Category: runner.CategoryNilInput, Reason: "participant"}
	if s.FailedNode == nil || *s.FailedNode != "k1" || !reflect.DeepEqual(s.Error, want) {
		t.Fatalf("trace failed_node %v error %+v, want k1 nil_input/participant", deref(s.FailedNode), s.Error)
	}
	for _, m := range []string{"unbanChatMember", "banChatMember", "banChatSenderChat"} {
		if n := len(f.TG.Calls(m)); n != 0 {
			t.Fatalf("%s called %d times, want 0", m, n)
		}
	}
}

// BP-19 换了新提交后，旧执行记录仍指着当时的提交，那次提交仍能打开当时的图。
func TestBP19_RecordKeepsItsCommit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	old := bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.AddLabels("旧图"), bp.Record())).Commit
	f.say(user(memberID, "Dee"), "hi")
	rec := f.waitRecord(t, 1)
	f.Settle(t)

	next := bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.AddLabels("新图"), bp.Record())).Commit
	if next == old {
		t.Fatalf("second commit %d, want a new one", next)
	}

	again := f.record(t, rec.ID)
	if again.CommitID != old || !slices.Equal(again.Labels, []string{"旧图"}) {
		t.Fatalf("record after the new commit: commit %d labels %v, want %d and [旧图]", again.CommitID, again.Labels, old)
	}
	if got := labelsIn(t, f.commitGraph(t, again.CommitID)); got != "旧图" {
		t.Fatalf("labels in the record's commit %q, want 旧图", got)
	}
	if got := labelsIn(t, f.commitGraph(t, next)); got != "新图" {
		t.Fatalf("labels in the new commit %q, want 新图", got)
	}
}

// commitGraph reads the main blueprint's graph of one commit through getBlueprintCommit.
func (f *fixture) commitGraph(t *testing.T, id int64) json.RawMessage {
	t.Helper()
	var c struct {
		Blueprints []struct {
			Key   string          `json:"key"`
			Graph json.RawMessage `json:"graph"`
		} `json:"blueprints"`
	}
	f.Owner.Get(t, f.path("blueprint-commits", itoa64(id))).MustStatus(t, http.StatusOK).JSON(t, &c)
	for _, b := range c.Blueprints {
		if b.Key == "main" {
			return b.Graph
		}
	}
	t.Fatalf("commit %d has no main blueprint", id)
	return nil
}

func labelsIn(t *testing.T, g json.RawMessage) string {
	t.Helper()
	var doc struct {
		Nodes []struct {
			Kind   string `json:"kind"`
			Config struct {
				Labels []string `json:"labels"`
			} `json:"config"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(g, &doc); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range doc.Nodes {
		if n.Kind == "add_labels" {
			out = append(out, n.Config.Labels...)
		}
	}
	return strings.Join(out, ",")
}

// BP-20 发言者资料缓存。
func TestBP20_SenderProfileCache(t *testing.T) {
	t.Parallel()
	chain := func(f *fixture) {
		bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, f.money(), bp.Record()))
	}
	t.Run("缓存期内只查一次", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		chain(f)
		// One after the other: two tasks running at once both miss the cache (no single-flight).
		f.say(user(memberID, "Dee"), "one")
		f.WaitRecords(t, f.Group.ID, 1, waitFor)
		f.say(user(memberID, "Dee"), "two")
		f.WaitRecords(t, f.Group.ID, 2, waitFor)
		f.Settle(t)
		if n := len(f.TG.Calls("getChat", memberID)); n != 1 {
			t.Fatalf("getChat for the sender %d times, want 1", n)
		}
		wantSources(t, f, records.SourceFetched, records.SourceCache)
	})
	t.Run("缓存设为 0", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		f.Root(t).Put(t, "/api/root/profile-cache", map[string]any{"kinds": []any{map[string]any{"kind": "sender", "ttl_seconds": 0}}}).
			MustStatus(t, http.StatusOK)
		chain(f)
		f.say(user(memberID, "Dee"), "one")
		f.WaitRecords(t, f.Group.ID, 1, waitFor)
		f.say(user(memberID, "Dee"), "two")
		f.WaitRecords(t, f.Group.ID, 2, waitFor)
		f.Settle(t)
		if n := len(f.TG.Calls("getChat", memberID)); n != 2 {
			t.Fatalf("getChat for the sender %d times, want 2", n)
		}
		wantSources(t, f, records.SourceFetched, records.SourceFetched)
	})
	t.Run("查资料失败照常决策", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		chain(f)
		f.TG.FailNext("getChat", memberID, 1, http.StatusInternalServerError, 0)
		f.say(user(memberID, "Dee"), "one")
		d := f.waitRecord(t, 1)
		dec := findStep(t, d.Trace, "decision")
		want := []records.Missing{{Kind: "sender", Status: "failed"}}
		if f.decisions() != 1 || dec.Status != records.StatusOK || dec.Decision == nil || !reflect.DeepEqual(dec.Decision.Missing, want) {
			t.Fatalf("decisions %d, step status %s decision %+v, want 1, ok and missing %+v", f.decisions(), dec.Status, dec.Decision, want)
		}
	})
}

// wantSources checks the sender profile of the group's records, oldest first.
func wantSources(t *testing.T, f *fixture, sources ...string) {
	t.Helper()
	rs := f.WaitRecords(t, f.Group.ID, len(sources), waitFor)
	for i, src := range sources {
		ps := f.record(t, rs[i].ID).Trace.Profiles
		if len(ps) != 1 || ps[0].Kind != "sender" || ps[0].Status != "ok" || ps[0].Source != src {
			t.Fatalf("record %d profiles %+v, want one ok sender profile from %s", i+1, ps, src)
		}
	}
}

// BP-21 run.at 和消息 date 都是 Unix 秒（6b442c8）：固定执行时钟下差 61 秒为真，差 60 秒为假。
func TestBP21_RunAtMinusMessageDate(t *testing.T) {
	t.Parallel()
	at := time.Now().Truncate(time.Second)
	f := start(t, func(s *setup) {
		s.opts.TuneRunner = func(o *runner.Options) { o.Clock = func() time.Time { return at } }
	})
	bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.Condition("run.at - evt.message.date > 60").Ref("c1")))
	id := f.debug(t)

	push := func(age int64) {
		f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: nextMsgID(), Date: int(at.Unix() - age), From: user(memberID, "Dee"), Text: "x"})
	}
	push(61)
	first := f.waitTraces(t, id, 1).Items[0].ID
	push(60)
	p := f.waitTraces(t, id, 2)
	second := p.Items[0].ID
	if second == first {
		second = p.Items[1].ID
	}
	if c := findStep(t, f.trace(t, id, first).Trace, "condition"); port(c) != "yes" {
		t.Fatalf("61s old: condition port %v, want yes", port(c))
	}
	if c := findStep(t, f.trace(t, id, second).Trace, "condition"); port(c) != "no" {
		t.Fatalf("60s old: condition port %v, want no", port(c))
	}
}
