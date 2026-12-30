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
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

func (f *fixture) debug(t *testing.T, id int64) {
	t.Helper()
	f.Owner.Patch(t, bpPath(f, id), map[string]any{"debug": true}).MustStatus(t, http.StatusOK)
}

func findStep(t *testing.T, tr records.Trace, kind string) records.Step {
	t.Helper()
	for _, s := range tr.Steps {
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
	f.enable(t, "分叉", bp.Chain(bp.Message, f.money().Ref("d1"), bp.Condition("d1.money.prob >= 0.5"), bp.AddLabels("疑似"), bp.Record()))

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
	id := f.enable(t, "分支决策", bp.Chain(bp.Message,
		bp.Condition(`src.message.text == "是"`).Else(bp.Decision(f.upstream(), bp.YesNo("money", "钱")).Ref("d2")),
		bp.AddLabels("走是"),
	))
	f.debug(t, id)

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
		id := f.enable(t, "先记录", bp.Chain(bp.Message, bp.Record().Name("记录"), f.money().Ref("d1").Name("金钱")))
		f.LLM.Script(unauthorized)
		f.say(user(memberID, "Dee"), "boom")
		d := f.waitRecord(t, 1)
		f.Settle(t)
		want := &records.FailedSummary{Node: "金钱", Category: runner.CategoryUpstream, Reason: "invalid_key"}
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
		id := f.enable(t, "后记录", bp.Chain(bp.Message, f.money().Ref("d1"), bp.Record()))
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
		id := f.enable(t, "看原文", bp.Chain(bp.Message, f.money().Ref("d1").Wire("event", "reply_message"), bp.Record()))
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
		want := &records.StepError{Category: runner.CategoryNilInput, Reason: "event"}
		if s.FailedNode == nil || *s.FailedNode != "d1" || !reflect.DeepEqual(s.Error, want) {
			t.Fatalf("non-reply trace failed_node %v error %+v, want d1 nil_input/event", deref(s.FailedNode), s.Error)
		}
		if d := f.decisions(); d != 1 {
			t.Fatalf("fakellm got %d requests in total, want 1", d)
		}
	})
	t.Run("记录被回复的消息", func(t *testing.T) {
		t.Parallel()
		f := start(t, func(s *setup) { s.group.ChatID = fixedChat })
		f.enable(t, "记原文", bp.Chain(bp.Message, bp.Record().Wire("event", "reply_message")))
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
	src := bp.MessageSource().Set("exclude", map[string]any{"admins": false, "bots": false, "channel_forwards": false})
	id := f.enable(t, "踢人", bp.ChainFrom(src, bp.Kick().Ref("k1")))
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

type versionPage struct {
	Items []struct {
		Version int `json:"version"`
	} `json:"items"`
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

func graphJSON(t *testing.T, d recordDetail) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(d.Graph)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// BP-18 清理旧版本不删有执行记录的版本，也不删刚被换下（宽限期内）的版本。
func TestBP18_VersionGCKeepsRecordedVersions(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	f := start(t, func(s *setup) { s.opts.Clock = clk })
	ver := func(n int) bp.Node { return bp.AddLabels("v" + itoa(n)) }
	id := f.CreateBlueprint(t, f.Owner, f.Group.ID, "多版本", bp.Chain(bp.Message, ver(1), bp.Record()))
	f.save(t, f.Owner, id, 1, bp.Chain(bp.Message, ver(2), bp.Record())).MustStatus(t, http.StatusCreated)
	f.Owner.Patch(t, bpPath(f, id), map[string]any{"enabled": true}).MustStatus(t, http.StatusOK)
	f.say(user(memberID, "Dee"), "on v2")
	rec := f.waitRecord(t, 1)
	f.Owner.Patch(t, bpPath(f, id), map[string]any{"enabled": false}).MustStatus(t, http.StatusOK)
	f.save(t, f.Owner, id, 2, bp.Chain(bp.Message, ver(3), bp.Record())).MustStatus(t, http.StatusCreated)
	f.save(t, f.Owner, id, 3, bp.Chain(bp.Message, ver(4), bp.Record())).MustStatus(t, http.StatusCreated)
	clk.Advance(2 * time.Hour)
	f.save(t, f.Owner, id, 4, bp.Chain(bp.Message, ver(5), bp.Record())).MustStatus(t, http.StatusCreated)

	var preview struct {
		Versions int `json:"versions"`
	}
	f.Owner.Get(t, f.path("blueprint-gc")).MustStatus(t, http.StatusOK).JSON(t, &preview)
	var run struct {
		Deleted int `json:"deleted"`
	}
	f.Owner.Post(t, f.path("blueprint-gc"), nil).MustStatus(t, http.StatusOK).JSON(t, &run)
	if preview.Versions != 2 || run.Deleted != 2 {
		t.Fatalf("gc preview %d deleted %d, want 2 and 2", preview.Versions, run.Deleted)
	}
	vs := testutil.Do[versionPage](t, f.Owner, http.MethodGet, bpPath(f, id, "versions"), nil, http.StatusOK)
	var left []int
	for _, v := range vs.Items {
		left = append(left, v.Version)
	}
	if !slices.Equal(left, []int{5, 4, 2}) {
		t.Fatalf("versions left %v, want [5 4 2]", left)
	}
	again := f.record(t, rec.ID)
	if again.Version != 2 || labelsIn(t, graphJSON(t, again)) != "v2" {
		t.Fatalf("record after gc: version %d labels %q, want 2 and v2", again.Version, labelsIn(t, graphJSON(t, again)))
	}
}

// BP-19 删除蓝图后同名可以再建，旧执行记录仍能打开并带当时的图。
func TestBP19_DeleteBlueprintKeepsRecords(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	id := f.enable(t, "旧蓝图", bp.Chain(bp.Message, bp.AddLabels("旧图"), bp.Record()))
	f.say(user(memberID, "Dee"), "hi")
	rec := f.waitRecord(t, 1)
	f.Settle(t)

	f.Owner.Delete(t, bpPath(f, id)).MustStatus(t, http.StatusNoContent)
	f.Owner.Get(t, bpPath(f, id)).MustStatus(t, http.StatusNotFound)
	f.CreateBlueprint(t, f.Owner, f.Group.ID, "旧蓝图", bp.Chain(bp.Message, bp.AddLabels("新图"), bp.Record()))

	again := f.record(t, rec.ID)
	if again.BlueprintID != id || labelsIn(t, graphJSON(t, again)) != "旧图" {
		t.Fatalf("record after delete: blueprint %d labels %q, want %d and 旧图", again.BlueprintID, labelsIn(t, graphJSON(t, again)), id)
	}
}

// BP-20 发言者资料缓存。
func TestBP20_SenderProfileCache(t *testing.T) {
	t.Parallel()
	chain := func(f *fixture) { f.enable(t, "资料", bp.Chain(bp.Message, f.money(), bp.Record())) }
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
	id := f.enable(t, "迟到", bp.Chain(bp.Message, bp.Condition("run.at - src.message.date > 60").Ref("c1")))
	f.debug(t, id)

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
