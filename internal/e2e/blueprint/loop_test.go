//go:build integration

package blueprint_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// BP-2 没有记录节点就不留数据：执行成功后数据库没有执行记录，Valkey 里搜不到消息内容。
func TestBP2_NoRecordNodeLeavesNoData(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.enable(t, "无记录", bp.Chain(bp.Message, f.money()))
	const marker = "MARKER-bp2-7c1f0e93"

	f.say(user(memberID, "Dee"), "转账 "+marker)
	f.Settle(t)

	reqs := f.LLM.Requests()
	if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), marker) {
		t.Fatalf("fakellm got %d requests, want 1 carrying the marker", len(reqs))
	}
	if n := f.recordCount(t); n != 0 {
		t.Fatalf("%d execution records, want 0", n)
	}
	if dump := f.valkeyDump(t); strings.Count(dump, marker) != 0 {
		t.Fatalf("marker found in Valkey:\n%s", dump)
	}
}

// BP-3 去重：同一个更新投两次只执行一次；同一次编辑投两次只多一条，编辑开关关着时编辑不执行。
func TestBP3_Dedup(t *testing.T) {
	t.Parallel()
	t.Run("同一更新投两次", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		f.enable(t, "去重", bp.Chain(bp.Message, f.money(), bp.Record()))
		fg, _ := f.TG.Group(f.Group.ChatID)
		m := models.Message{ID: nextMsgID(), Date: int(time.Now().Unix()), Text: "twice",
			Chat: models.Chat{ID: f.Group.ChatID, Type: models.ChatTypeSupergroup, Title: fg.Title}, From: user(memberID, "Dee")}
		f.TG.PushUpdateTwice(models.Update{Message: &m})
		f.Settle(t)
		if n, d := f.recordCount(t), f.decisions(); n != 1 || d != 1 {
			t.Fatalf("records %d decisions %d, want 1 and 1", n, d)
		}
	})
	t.Run("编辑开关开着，同一次编辑投两次", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		f.enable(t, "编辑", bp.ChainFrom(bp.MessageSource().Set("edits", true), f.money(), bp.Record()))
		id := f.say(user(memberID, "Dee"), "before")
		f.WaitRecords(t, f.Group.ID, 1, waitFor)
		edit := models.Message{ID: id, From: user(memberID, "Dee"), Text: "after"}
		at := int(time.Now().Unix()) + 5
		f.TG.PushGroupEdit(f.Group.ChatID, edit, at)
		f.TG.PushGroupEdit(f.Group.ChatID, edit, at)
		f.Settle(t)
		page := f.records(t)
		if page.Total != 2 {
			t.Fatalf("records total %d, want 2", page.Total)
		}
		if newest := page.Items[0]; !newest.Edited || newest.Summary.Excerpt != "after" {
			t.Fatalf("newest record edited=%v excerpt %q, want true and %q", newest.Edited, newest.Summary.Excerpt, "after")
		}
		if page.Items[1].Edited {
			t.Fatal("original message's record is marked edited")
		}
	})
	t.Run("编辑开关关着", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		f.enable(t, "不看编辑", bp.Chain(bp.Message, f.money(), bp.Record()))
		id := f.say(user(memberID, "Dee"), "before")
		f.WaitRecords(t, f.Group.ID, 1, waitFor)
		f.TG.PushGroupEdit(f.Group.ChatID, models.Message{ID: id, From: user(memberID, "Dee"), Text: "after"}, int(time.Now().Unix())+5)
		f.Settle(t)
		if n, d := f.recordCount(t), f.decisions(); n != 1 || d != 1 {
			t.Fatalf("records %d decisions %d after an edit with edits off, want 1 and 1", n, d)
		}
	})
}

// BP-4 入群、置顶、改群名这几种服务消息不执行蓝图。
func TestBP4_ServiceMessagesDoNotRun(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	bpID := f.enable(t, "服务消息", bp.Chain(bp.Message, f.money(), bp.Record()))
	f.Owner.Patch(t, bpPath(f, bpID), map[string]any{"debug": true}).MustStatus(t, http.StatusOK)

	for _, kind := range []string{faketg.ServiceJoin, faketg.ServicePin, faketg.ServiceChatInfo} {
		f.TG.PushServiceMessage(f.Group.ChatID, kind, memberID)
	}
	f.Settle(t)
	if n, d, tr := f.recordCount(t), f.decisions(), f.traces(t, bpID).Total; n != 0 || d != 0 || tr != 0 {
		t.Fatalf("service messages: records %d decisions %d debug traces %d, want 0 0 0", n, d, tr)
	}

	f.say(user(memberID, "Dee"), "普通消息")
	f.Settle(t)
	if n, d := f.recordCount(t), f.decisions(); n != 1 || d != 1 {
		t.Fatalf("plain message after them: records %d decisions %d, want 1 and 1", n, d)
	}
}

// BP-5 失败留临时执行日志，且日志里没有消息内容。
func TestBP5_FailureKeepsTraceWithoutLeakingContent(t *testing.T) {
	t.Parallel()
	// debug, not trace: trace logs every raw Telegram update on purpose (bot/bot.go).
	f := start(t, func(s *setup) {
		s.opts.Configure = func(c *config.Config) { c.Log.Level = "debug" }
	})
	bpID := f.enable(t, "失败", bp.Chain(bp.Message, f.money().Ref("d1").Name("金钱"), bp.Record()))
	const marker = "MARKER-bp5-a91d3c"
	f.LLM.Script(fakellm.Step{Status: http.StatusUnauthorized, Body: `{"error":{"code":"unauthorized","message":"bad key"}}`})

	f.say(user(memberID, "Dee"), "转账 "+marker)
	f.Settle(t)

	if n := f.recordCount(t); n != 0 {
		t.Fatalf("%d execution records, want 0", n)
	}
	p := f.traces(t, bpID)
	if p.Total != 1 || len(p.Items) != 1 {
		t.Fatalf("traces total %d items %d, want 1", p.Total, len(p.Items))
	}
	s := p.Items[0]
	wantErr := &records.StepError{Category: runner.CategoryUpstream, Reason: "invalid_key"}
	if s.Outcome != records.OutcomeFailed || s.KeptFor != records.KeptForFailed || s.FailedNode == nil || *s.FailedNode != "d1" ||
		!reflect.DeepEqual(s.Error, wantErr) || s.Recorded {
		t.Fatalf("trace summary %+v (failed_node %v error %+v), want failed/failed at d1 with upstream/invalid_key", s, deref(s.FailedNode), s.Error)
	}
	logs := f.log.String()
	if !strings.Contains(logs, `"reason":"invalid_key"`) {
		t.Fatalf("log does not record the failure; is the log captured?\n%s", logs)
	}
	if n := strings.Count(logs, marker); n != 0 {
		t.Fatalf("log contains the message text %d times", n)
	}
}

// BP-6 排队超过 queue.max_wait（默认 10 分钟）：不调上游、不做动作，每张启用的蓝图各留一条 expired
// 临时执行日志；排着的延迟删除照常执行。
func TestBP6_QueuedTooLongExpires(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	f := start(t, func(s *setup) {
		s.opts.Clock = clk
		s.opts.Configure = func(c *config.Config) { c.App.Roles = []string{"http", "bot"} }
	})
	send := f.enable(t, "发提醒", bp.Chain(bp.Message, bp.SendMessage("提醒", 2)))
	judge := f.enable(t, "判断", bp.Chain(bp.Message, f.money(), bp.Record()))

	w1 := f.StartPeer(t, "worker")
	f.say(user(memberID, "Dee"), "first")
	f.WaitRecords(t, f.Group.ID, 1, waitFor)
	sent := f.TG.WaitFor("sendMessage", 1, waitFor)
	if len(sent) != 1 {
		t.Fatalf("sendMessage %d times, want 1", len(sent))
	}
	w1.Stop()
	stoppedAt := time.Now()

	f.say(user(memberID, "Dee"), "late")
	if !testutil.Poll(waitFor, 10*time.Millisecond, func() bool {
		n, err := f.Valkey.LLen(t.Context(), "asynq:{default}:pending").Result()
		return err == nil && n == 1
	}) {
		t.Fatal("the second message's task was never queued")
	}
	clk.Advance(11 * time.Minute)
	f.StartPeer(t, "worker")

	for _, id := range []int64{send, judge} {
		p := f.waitTraces(t, id, 1)
		s := p.Items[0]
		if p.Total != 1 || s.Outcome != records.OutcomeExpired || s.KeptFor != records.KeptForExpired || s.Error != nil || s.FailedNode != nil ||
			s.QueuedMS == nil || *s.QueuedMS < (10*time.Minute).Milliseconds() {
			t.Fatalf("blueprint %d traces total %d, first %+v (queued_ms %v)", id, p.Total, s, deref(s.QueuedMS))
		}
		if steps := f.trace(t, id, s.ID).Trace.Steps; len(steps) != 0 {
			t.Fatalf("expired trace of blueprint %d has steps %v", id, steps)
		}
	}
	dels := f.TG.WaitFor("deleteMessage", 1, waitFor)
	if len(dels) != 1 || dels[0].Params["message_id"] != itoa(sent[0].MessageID) || !dels[0].At.After(stoppedAt) {
		t.Fatalf("deleteMessage calls %+v, want one for message %d after the first worker stopped", dels, sent[0].MessageID)
	}
	if n, d, s := f.recordCount(t), f.decisions(), len(f.TG.Calls("sendMessage")); n != 1 || d != 1 || s != 1 {
		t.Fatalf("after the expired task: records %d decisions %d sendMessage %d, want 1 1 1", n, d, s)
	}
}

// BP-7 权限和跨群隔离。
func TestBP7_AccessAndGroupIsolation(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	bpA := f.enable(t, "A", bp.Chain(bp.Message, f.money().Ref("d1"), bp.Record()))
	f.LLM.Script(fakellm.Step{Status: http.StatusUnauthorized, Body: `{"error":{"code":"unauthorized","message":"bad key"}}`})
	f.say(user(memberID, "Dee"), "fails")
	traceA := f.waitTraces(t, bpA, 1).Items[0].ID
	f.say(user(memberID, "Dee"), "ok")
	recA := f.WaitRecords(t, f.Group.ID, 1, waitFor)[0].ID

	gB := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Members: []int64{memberID}})
	bpB := f.EnableBlueprint(t, f.Owner, gB.ID, "B", bp.Chain(bp.Message, bp.Record()))
	f.TG.PushGroupMessage(gB.ChatID, models.Message{ID: nextMsgID(), From: user(memberID, "Dee"), Text: "in B"})
	recB := f.WaitRecords(t, gB.ID, 1, waitFor)[0].ID

	stray := f.Login(t, strayID)
	for _, p := range []string{
		bpPath(f, bpA), bpPath(f, bpA, "traces"), bpPath(f, bpA, "traces", traceA),
		f.path("records"), f.path("records", itoa64(recA)),
	} {
		stray.Get(t, p).MustStatus(t, http.StatusNotFound)
	}
	for _, p := range []string{bpPath(f, bpB), bpPath(f, bpB, "traces"), f.path("records", itoa64(recB))} {
		f.Owner.Get(t, p).MustStatus(t, http.StatusNotFound)
	}
	f.Owner.Get(t, bpPath(f, bpA)).MustStatus(t, http.StatusOK)
	f.Owner.Get(t, testutil.GroupPath(gB.ID, "records", itoa64(recB))).MustStatus(t, http.StatusOK)

	f.Admin.Post(t, f.path("blueprint-gc"), nil).MustStatus(t, http.StatusForbidden)
	f.Owner.Get(t, "/api/root/blueprint-gc").MustStatus(t, http.StatusNotFound)
	f.Owner.Post(t, "/api/root/blueprint-gc", nil).MustStatus(t, http.StatusNotFound)
	f.Owner.Post(t, f.path("blueprint-gc"), nil).MustStatus(t, http.StatusOK)
}

// BP-8 总超时：上游不响应时以 timeout/task_timeout 结束，任务暂存已删除。
func TestBP8_TaskTimeout(t *testing.T) {
	t.Parallel()
	f := start(t, func(s *setup) {
		s.opts.TuneRunner = func(o *runner.Options) { o.TaskTimeout = time.Second }
	})
	bpID := f.enable(t, "超时", bp.Chain(bp.Message, f.money().Ref("d1"), bp.Record()))
	arrived := make(chan struct{}, 1)
	f.LLM.Script(fakellm.Step{Delay: 30 * time.Second, Arrived: arrived})

	f.say(user(memberID, "Dee"), "hang")
	select {
	case <-arrived:
	case <-time.After(waitFor):
		t.Fatal("the decision request never reached fakellm")
	}
	s := f.waitTraces(t, bpID, 1).Items[0]
	f.Settle(t)
	wantErr := &records.StepError{Category: runner.CategoryTimeout, Reason: runner.ReasonTaskTimeout}
	if s.Outcome != records.OutcomeFailed || s.FailedNode == nil || *s.FailedNode != "d1" || !reflect.DeepEqual(s.Error, wantErr) {
		t.Fatalf("trace %+v (failed_node %v error %+v), want failed at d1 with timeout/task_timeout", s, deref(s.FailedNode), s.Error)
	}
	if keys := f.taskKeys(t); len(keys) != 0 {
		t.Fatalf("task staging left behind: %v", keys)
	}
	if n := f.recordCount(t); n != 0 {
		t.Fatalf("%d execution records, want 0", n)
	}
}
