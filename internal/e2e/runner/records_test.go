//go:build integration

package runner_test

import (
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

// recChat is a fixed supergroup ID, so message links can be written out: https://t.me/c/1234567890/<id>.
const recChat = int64(-1001234567890)

func msgLink(id int) string { return "https://t.me/c/1234567890/" + strconv.Itoa(id) }

// startRecords is startCall on recChat.
func startRecords(t *testing.T, tune func(*testutil.AppOptions)) *callFixture {
	t.Helper()
	f := &callFixture{llm: fakellm.New(t)}
	o := testutil.AppOptions{LLM: f.llm}
	if tune != nil {
		tune(&o)
	}
	f.AppEnv = testutil.StartApp(t, o)
	f.g = f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Members: []int64{memberID}, ChatID: recChat})
	f.owner = f.Login(t, ownerID)
	return f
}

// recView is an execution record as the record page reads it.
type recView struct {
	ID       int64           `json:"id"`
	CommitID int64           `json:"commit_id"`
	Labels   []string        `json:"labels"`
	Summary  records.Summary `json:"summary"`
	Trace    records.Trace   `json:"trace"`
}

func (f *callFixture) recordN(t *testing.T, n int) recView {
	t.Helper()
	rs := f.WaitRecords(t, f.g.ID, n, waitFor)
	return testutil.Do[recView](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "records", strconv.FormatInt(rs[n-1].ID, 10)), nil, http.StatusOK)
}

type summaryView struct {
	Excerpt string
	Subject *records.Subject
	Link    string
	Failed  *records.FailedSummary
}

func viewSummary(s records.Summary) summaryView {
	v := summaryView{Excerpt: s.Excerpt, Subject: s.Subject, Failed: s.Failed}
	if s.Link != nil {
		v.Link = *s.Link
	}
	return v
}

func (f *callFixture) setDebug(t *testing.T, bpID int64) {
	t.Helper()
	f.owner.Patch(t, testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(bpID, 10)), map[string]any{"debug": true}).
		MustStatus(t, http.StatusOK)
}

func (f *callFixture) clearLogs(t *testing.T, bpID int64) {
	t.Helper()
	f.owner.Delete(t, testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(bpID, 10), "traces")).MustStatus(t, http.StatusNoContent)
}

// allLogs is every temporary execution log of a blueprint on one page (the cap is 50, a page up to 100).
func (f *callFixture) allLogs(t *testing.T, bpID int64) tracePage {
	t.Helper()
	return testutil.Do[tracePage](t, f.owner, http.MethodGet,
		testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(bpID, 10), "traces")+"?limit=100", nil, http.StatusOK)
}

type recordBP struct {
	BlueprintID  int64
	RecordedHere bool
}

// recordBlueprints are the execution_record_blueprints rows of a record, by blueprint ID.
func (f *callFixture) recordBlueprints(t *testing.T, recordID int64) []recordBP {
	t.Helper()
	var rows []store.ExecutionRecordBlueprint
	if err := f.DB.Where("record_id = ?", recordID).Order("blueprint_id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := []recordBP{}
	for _, r := range rows {
		out = append(out, recordBP{r.BlueprintID, r.RecordedHere})
	}
	return out
}

// listRecordIDs are the IDs the record page lists for query, newest first, and the total it reports.
func (f *callFixture) listRecordIDs(t *testing.T, query string) ([]int64, int64) {
	t.Helper()
	p := testutil.Do[struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
		Total int64 `json:"total"`
	}](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "records")+query, nil, http.StatusOK)
	ids := []int64{}
	for _, it := range p.Items {
		ids = append(ids, it.ID)
	}
	return ids, p.Total
}

// rawStep is the step of node in blueprint key's frames, as the record API sends it.
func (f *callFixture) rawStep(t *testing.T, recordID int64, key, node string) map[string]any {
	t.Helper()
	var d struct {
		Trace struct {
			Main map[string]any `json:"main"`
		} `json:"trace"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "records", strconv.FormatInt(recordID, 10))).MustStatus(t, http.StatusOK).JSON(t, &d)
	var found map[string]any
	var walk func(fr map[string]any)
	walk = func(fr map[string]any) {
		bpKey, _ := fr["blueprint"].(map[string]any)["key"].(string)
		steps, _ := fr["steps"].([]any)
		for _, s := range steps {
			st, _ := s.(map[string]any)
			if bpKey == key && st["node_id"] == node {
				found = st
			}
			if call, ok := st["call"].(map[string]any); ok {
				if sub, ok := call["frame"].(map[string]any); ok {
					walk(sub)
				}
			}
		}
	}
	walk(d.Trace.Main)
	if found == nil {
		t.Fatalf("record %d has no step %s/%s", recordID, key, node)
	}
	return found
}

// subjectMissing reads the step's subject_missing mark; contracts/execution.md §2.2 names the mark but not
// where it sits, read here as the record node's record.subject_missing.
func subjectMissing(step map[string]any) bool {
	rec, _ := step["record"].(map[string]any)
	v, _ := rec["subject_missing"].(bool)
	return v
}

func callFrameBP(t *testing.T, tr records.Trace, node string) records.FrameBlueprint {
	t.Helper()
	for _, s := range tr.Main.Steps {
		if s.NodeID == node && s.Call != nil && s.Call.Frame != nil {
			return s.Call.Frame.Blueprint
		}
	}
	t.Fatalf("no call frame for %s in %v", node, walked(tr))
	return records.FrameBlueprint{}
}

// E13 主蓝图、子蓝图各一个记录节点，主体先 evt（主蓝图）后 evt.reply_message（子蓝图）：只写一条执行记录，
// 主体按后走过的（被回复的消息：摘要、对象、链接都是它的），指向执行时的提交，execution_record_blueprints
// 一行（子蓝图，recorded_here=true）。对照：主体顺序反过来（子蓝图先、主蓝图后），主体是事件本身。
func TestE13_RecordNodesInMainAndSubWriteOneRecordWithTheLastSubject(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	ad := bp.Sub("ad", bp.Message).Name("广告检测").Chain(bp.Record().Input("subject", "evt.reply_message"))
	c := f.commit(t, bp.Chain(bp.Message, bp.Record().Input("subject", "evt"), bp.Call("ad")), ad)
	adID := c.Blueprints["ad"]

	_, orig := f.postReply("看这个")
	rec := f.recordN(t, 1)
	f.Settle(t)
	testutil.Eq(t, "records", recordCount(t, f.AppEnv, f.g.ID), 1)
	testutil.Eq(t, "outcome", rec.Trace.Outcome, records.OutcomeOK)
	testutil.Eq(t, "recorded at", rec.Trace.Recorded, []records.RecordedAt{{Blueprint: "main", Node: "r1"}, {Blueprint: "ad", Node: "r1"}})
	testutil.Eq(t, "subject", rec.Trace.Subject, "reply")
	testutil.Eq(t, "summary", viewSummary(rec.Summary), summaryView{Excerpt: "原消息", Subject: &records.Subject{Name: "Ann"}, Link: msgLink(orig)})
	testutil.Eq(t, "record commit", rec.CommitID, c.Commit)
	testutil.Eq(t, "trace commit", *rec.Trace.Commit, c.Commit)
	testutil.Eq(t, "record blueprints", f.recordBlueprints(t, rec.ID), []recordBP{{adID, true}})

	c2 := f.commit(t, bp.Chain(bp.Message, bp.Call("ad"), bp.Record().Input("subject", "evt")), ad)
	id, _ := f.postReply("再看这个")
	rec = f.recordN(t, 2)
	testutil.Eq(t, "recorded at, sub first", rec.Trace.Recorded, []records.RecordedAt{{Blueprint: "ad", Node: "r1"}, {Blueprint: "main", Node: "r1"}})
	testutil.Eq(t, "subject, sub first", rec.Trace.Subject, "event")
	testutil.Eq(t, "summary, sub first", viewSummary(rec.Summary), summaryView{Excerpt: "再看这个", Subject: &records.Subject{Name: "Mem"}, Link: msgLink(id)})
	testutil.Eq(t, "record commit, sub first", rec.CommitID, c2.Commit)
	testutil.Eq(t, "record blueprints, sub first", f.recordBlueprints(t, rec.ID), []recordBP{{adID, true}})
}

// E14 记录节点主体 evt.reply_message，这次的消息没有回复：当作空，沿用前面记录节点的主体（evt → event），
// 这一步照常走 out、标 subject_missing，执行不失败、照常写执行记录。对照：有回复时主体是被回复的消息，
// 不标 subject_missing。
func TestE14_ReplySubjectWithoutAReplyKeepsTheEarlierSubject(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	f.commit(t, bp.Chain(bp.Message, bp.Record().Input("subject", "evt"), bp.Record().Input("subject", "evt.reply_message"), bp.AddLabels("after")))

	id := f.post("没有回复")
	rec := f.recordN(t, 1)
	testutil.Eq(t, "outcome without a reply", rec.Trace.Outcome, records.OutcomeOK)
	testutil.Eq(t, "walked without a reply", walked(rec.Trace), []string{"main/message/ok", "main/r1/ok", "main/r2/ok", "main/l1/ok"})
	testutil.Eq(t, "labels without a reply", rec.Labels, []string{"after"})
	testutil.Eq(t, "subject without a reply", rec.Trace.Subject, "event")
	testutil.Eq(t, "summary without a reply", viewSummary(rec.Summary), summaryView{Excerpt: "没有回复", Subject: &records.Subject{Name: "Mem"}, Link: msgLink(id)})
	testutil.Eq(t, "r2 subject_missing without a reply", subjectMissing(f.rawStep(t, rec.ID, "main", "r2")), true)
	testutil.Eq(t, "r1 subject_missing without a reply", subjectMissing(f.rawStep(t, rec.ID, "main", "r1")), false)

	_, orig := f.postReply("有回复")
	rec = f.recordN(t, 2)
	testutil.Eq(t, "subject with a reply", rec.Trace.Subject, "reply")
	testutil.Eq(t, "summary with a reply", viewSummary(rec.Summary), summaryView{Excerpt: "原消息", Subject: &records.Subject{Name: "Ann"}, Link: msgLink(orig)})
	testutil.Eq(t, "r2 subject_missing with a reply", subjectMissing(f.rawStep(t, rec.ID, "main", "r2")), false)
}

// E15 只有子蓝图开调试，被调用两次：这张子蓝图一份临时执行日志（ID {任务}-{子蓝图 ID}、事件快照），两段都在里面、
// 不带主蓝图的步骤；主蓝图没有。US6 场景 7：主蓝图开调试时主蓝图一份整条路（含子蓝图里的步骤），子蓝图没开
// 调试时不另留。
func TestE15_DebugOnlyOnASubBlueprintKeepsBothOfItsSegmentsInOneLog(t *testing.T) {
	t.Parallel()
	t.Run("只有子蓝图开调试", func(t *testing.T) {
		t.Parallel()
		f := startRecords(t, nil)
		ad := bp.Sub("ad", bp.Message).Name("广告检测").Chain(bp.AddLabels("in_sub"))
		c := f.commit(t, bp.Chain(bp.Message, bp.Call("ad"), bp.Call("ad"), bp.Record()), ad)
		adID := c.Blueprints["ad"]
		f.setDebug(t, adID)

		msg := f.post("你好")
		rec := f.recordN(t, 1)
		logs := waitTraces(t, f.owner, f.g.ID, adID, 1)
		f.Settle(t)
		testutil.Eq(t, "sub blueprint logs", f.logs(t, adID).Total, 1)
		got := viewLog(logs.Items[0])
		got.Outcome = ""
		wantID := rec.Trace.Task + "-" + strconv.FormatInt(adID, 10)
		testutil.Eq(t, "sub blueprint log", got, logView{ID: wantID, Task: rec.Trace.Task, KeptFor: records.KeptForDebug})
		subTr := f.log(t, adID, wantID)
		testutil.Eq(t, "sub log snapshot message", subTr.Snapshot.Message.ID, msg)
		testutil.Eq(t, "sub log steps", walked(subTr), []string{"ad/start/ok", "ad/l1/ok", "ad/start/ok", "ad/l1/ok"})
		testutil.Eq(t, "main blueprint logs", f.logs(t, c.Main).Total, 0)
	})
	t.Run("主蓝图开调试", func(t *testing.T) {
		t.Parallel()
		f := startRecords(t, nil)
		ad := bp.Sub("ad", bp.Message).Name("广告检测").Chain(bp.AddLabels("in_sub"))
		c := f.commit(t, bp.Chain(bp.Message, bp.Call("ad"), bp.Record()), ad)
		f.setDebug(t, c.Main)

		f.post("你好")
		rec := f.recordN(t, 1)
		logs := waitTraces(t, f.owner, f.g.ID, c.Main, 1)
		f.Settle(t)
		task := rec.Trace.Task
		testutil.Eq(t, "main blueprint log", viewLog(logs.Items[0]), logView{ID: task, Task: task, Outcome: records.OutcomeOK, KeptFor: records.KeptForDebug})
		testutil.Eq(t, "main log steps", walked(f.log(t, c.Main, task)),
			[]string{"main/message/ok", "main/call1/ok", "ad/start/ok", "ad/l1/ok", "main/r1/ok"})
		testutil.Eq(t, "sub blueprint logs", f.logs(t, c.Blueprints["ad"]).Total, 0)
	})
}

// 两张子蓝图都开着调试模式，这次只调用了其中一张：被调用的那张一份，没被调用的不写。
func TestDebugOnASubBlueprintThatWasNotCalledWritesNothing(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	a := bp.Sub("a", bp.Message).Name("甲").Chain(bp.AddLabels("in_a"))
	b := bp.Sub("b", bp.Message).Name("乙").Chain(bp.AddLabels("in_b"))
	c := f.commit(t, bp.Chain(bp.Message, bp.Call("a"), bp.Record()), a, b)
	f.setDebug(t, c.Blueprints["a"])
	f.setDebug(t, c.Blueprints["b"])

	f.post("甲")
	rec := f.recordN(t, 1)
	waitTraces(t, f.owner, f.g.ID, c.Blueprints["a"], 1)
	f.Settle(t)
	testutil.Eq(t, "walked", walked(rec.Trace), []string{"main/message/ok", "main/call1/ok", "a/start/ok", "a/l1/ok", "main/r1/ok"})
	testutil.Eq(t, "logs of the called sub blueprint", f.logs(t, c.Blueprints["a"]).Total, 1)
	testutil.Eq(t, "logs of the sub blueprint not called", f.logs(t, c.Blueprints["b"]).Total, 0)
}

// E16 主蓝图和子蓝图都开调试，各一份；清空子蓝图的临时执行日志后子蓝图没有了，主蓝图那份还在。
func TestE16_ClearingASubBlueprintsLogsKeepsTheMainBlueprints(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	ad := bp.Sub("ad", bp.Message).Name("广告检测").Chain(bp.AddLabels("in_sub"))
	c := f.commit(t, bp.Chain(bp.Message, bp.Call("ad"), bp.Record()), ad)
	adID := c.Blueprints["ad"]
	f.setDebug(t, c.Main)
	f.setDebug(t, adID)

	f.post("你好")
	task := f.recordN(t, 1).Trace.Task
	waitTraces(t, f.owner, f.g.ID, c.Main, 1)
	waitTraces(t, f.owner, f.g.ID, adID, 1)
	f.Settle(t)
	testutil.Eq(t, "sub blueprint logs before clearing", f.logs(t, adID).Total, 1)

	f.clearLogs(t, adID)
	testutil.Eq(t, "sub blueprint logs after clearing", f.logs(t, adID).Total, 0)
	main := f.logs(t, c.Main)
	testutil.Eq(t, "main blueprint logs after clearing", main.Total, 1)
	testutil.Eq(t, "main blueprint log after clearing", main.Items[0].ID, task)
}

// E17 主蓝图、子蓝图各加标签，有重复：执行记录里合并去重，按第一次加上的顺序。
func TestE17_LabelsFromMainAndSubAreMergedWithoutDuplicates(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	tag := bp.Sub("tag", bp.Message).Name("打标").Chain(bp.AddLabels("b", "d"))
	f.commit(t, bp.Chain(bp.Message, bp.AddLabels("a", "b"), bp.Call("tag"), bp.AddLabels("c", "a"), bp.Record()), tag)

	f.post("你好")
	rec := f.recordN(t, 1)
	testutil.Eq(t, "trace labels", rec.Trace.Labels, []string{"a", "b", "d", "c"})
	testutil.Eq(t, "record labels", rec.Labels, []string{"a", "b", "d", "c"})
}

// E18 执行停在主蓝图的群KV库等待上时有人提交了新的子蓝图：这次执行仍用开始时的 head（执行记录的提交、
// 子蓝图的版本都是旧的）；下一次执行用新提交。
func TestE18_ACommitDuringAnExecutionDoesNotChangeIt(t *testing.T) {
	t.Parallel()
	g := newGate()
	f := startRecords(t, func(o *testutil.AppOptions) { o.TuneGroupKV = func(k *groupkv.Options) { k.Sleep = g.sleep } })
	t.Cleanup(g.release)
	limitKV(t, f.AppEnv, f.g.ID)
	v1 := bp.Sub("ver", bp.Message).Name("版本").Chain(bp.AddLabels("v1"))
	a := f.commit(t, bp.Chain(bp.Message, warnChain(), bp.Call("ver"), bp.Record()), v1)
	verID := a.Blueprints["ver"]

	f.post("用掉唯一的名额")
	first := f.recordN(t, 1)
	testutil.Eq(t, "first record commit", first.CommitID, a.Commit)
	f.post("要等")
	g.waitEntered(t, 1)
	b := bp.Commit(t, f, bp.Set{Group: f.g.ID, By: ownerID, Subs: []bp.Blueprint{bp.Sub("ver", bp.Message).Name("版本").Chain(bp.AddLabels("v2"))}})
	g.release()

	waited := f.recordN(t, 2)
	testutil.Eq(t, "waiting execution: record commit", waited.CommitID, a.Commit)
	testutil.Eq(t, "waiting execution: trace commit", *waited.Trace.Commit, a.Commit)
	testutil.Eq(t, "waiting execution: labels", waited.Labels, []string{"v1"})
	testutil.Eq(t, "waiting execution: sub blueprint", callFrameBP(t, waited.Trace, "call1"),
		records.FrameBlueprint{ID: verID, Key: "ver", Name: "版本", Version: 1})

	f.post("下一次")
	next := f.recordN(t, 3)
	testutil.Eq(t, "next execution: record commit", next.CommitID, b.Commit)
	testutil.Eq(t, "next execution: labels", next.Labels, []string{"v2"})
	testutil.Eq(t, "next execution: sub blueprint", callFrameBP(t, next.Trace, "call1"),
		records.FrameBlueprint{ID: verID, Key: "ver", Name: "版本", Version: 2})
}

type actionView struct {
	BlueprintID int64
	NodeID      string
	RecordID    int64
	Result      string
}

// E19 子蓝图里的删除消息和主蓝图里的封禁各做了动作：两条动作日志都指向这条执行记录，蓝图是节点所在的那张；
// 按任务也能找到这条执行记录。
func TestE19_ActionsInASubBlueprintPointAtTheRecord(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	del := bp.Sub("del", bp.Message).Name("删").Chain(bp.Delete())
	c := f.commit(t, bp.Chain(bp.Message, bp.Call("del"), bp.Ban(), bp.Record()), del)

	f.post("广告")
	rec := f.recordN(t, 1)
	f.Settle(t)
	page := testutil.Do[struct {
		Items []struct {
			Action      string  `json:"action"`
			BlueprintID *int64  `json:"blueprint_id"`
			NodeID      *string `json:"node_id"`
			RecordID    *int64  `json:"record_id"`
			Result      string  `json:"result"`
		} `json:"items"`
	}](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "action-logs")+"?limit=100", nil, http.StatusOK)
	got := map[string]actionView{}
	for _, it := range page.Items {
		v := actionView{Result: it.Result}
		if it.BlueprintID != nil {
			v.BlueprintID = *it.BlueprintID
		}
		if it.NodeID != nil {
			v.NodeID = *it.NodeID
		}
		if it.RecordID != nil {
			v.RecordID = *it.RecordID
		}
		got[it.Action] = v
	}
	testutil.Eq(t, "action logs", got, map[string]actionView{
		"delete_message": {BlueprintID: c.Blueprints["del"], NodeID: "a1", RecordID: rec.ID, Result: "ok"},
		"ban":            {BlueprintID: c.Main, NodeID: "a1", RecordID: rec.ID, Result: "ok"},
	})
	ref := testutil.Do[struct {
		RecordID int64 `json:"record_id"`
	}](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "records", "by-trace", rec.Trace.Task), nil, http.StatusOK)
	testutil.Eq(t, "record by task", ref.RecordID, rec.ID)
}

// US6 场景 5：走过记录节点之后子蓝图里的节点失败、没被接住：照常写执行记录，outcome failed，摘要标明失败在
// 哪张蓝图的哪一步，主蓝图另有一份失败的临时执行日志。对照：失败在记录节点之前，只留临时执行日志、不写
// 执行记录。
func TestUS6_S5_FailureAfterARecordNodeIsRecorded(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	del := bp.Sub("del", bp.Message).Name("删").Chain(bp.Delete())
	c := f.commit(t, bp.Chain(bp.Message, bp.Record(), bp.Call("del")), del)

	f.TG.FailNext("deleteMessage", f.g.ChatID, 1, http.StatusInternalServerError, 0)
	id := f.post("删不掉")
	rec := f.recordN(t, 1)
	waitTraces(t, f.owner, f.g.ID, c.Main, 1)
	f.Settle(t)
	testutil.Eq(t, "outcome", rec.Trace.Outcome, records.OutcomeFailed)
	testutil.Eq(t, "walked", walked(rec.Trace), []string{"main/message/ok", "main/r1/ok", "main/call1/ok", "del/start/ok", "del/a1/failed"})
	testutil.Eq(t, "summary", viewSummary(rec.Summary), summaryView{Excerpt: "删不掉", Subject: &records.Subject{Name: "Mem"}, Link: msgLink(id),
		Failed: &records.FailedSummary{Blueprint: "del", Node: "a1", Category: runner.CategoryAction, Reason: "telegram_unavailable"}})
	testutil.Eq(t, "main blueprint logs", f.logs(t, c.Main).Total, 1)

	f.commit(t, bp.Chain(bp.Message, bp.Call("del"), bp.Record()), del)
	f.TG.FailNext("deleteMessage", f.g.ChatID, 1, http.StatusInternalServerError, 0)
	f.post("又删不掉")
	waitTraces(t, f.owner, f.g.ID, c.Main, 2)
	f.Settle(t)
	testutil.Eq(t, "records after a failure before any record node", recordCount(t, f.AppEnv, f.g.ID), 1)
	testutil.Eq(t, "main blueprint logs after a failure before any record node", f.logs(t, c.Main).Total, 2)
}

// US6 场景 10：主蓝图、子蓝图都开调试，跑 51 次：各留 50 份，最早的那次两边都被挤掉。
func TestUS6_S10_FiftyLogsPerBlueprint(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	ad := bp.Sub("ad", bp.Message).Name("广告检测").Chain(bp.AddLabels("in_sub"))
	c := f.commit(t, bp.Chain(bp.Message, bp.Call("ad"), bp.Record()), ad)
	adID := c.Blueprints["ad"]
	f.setDebug(t, c.Main)
	f.setDebug(t, adID)

	f.post("第 1 条")
	oldest := f.recordN(t, 1).Trace.Task
	for i := 2; i <= 51; i++ {
		f.post("第 " + strconv.Itoa(i) + " 条")
	}
	newest := f.recordN(t, 51).Trace.Task
	tasks := func(p tracePage) []string {
		out := []string{}
		for _, it := range p.Items {
			out = append(out, it.Task)
		}
		slices.Sort(out)
		return out
	}
	var main, sub tracePage
	if !testutil.Poll(waitFor, 20*time.Millisecond, func() bool {
		main, sub = f.allLogs(t, c.Main), f.allLogs(t, adID)
		return slices.Contains(tasks(main), newest) && slices.Contains(tasks(sub), newest)
	}) {
		t.Fatalf("the 51st execution's logs did not appear: main %d, sub %d", main.Total, sub.Total)
	}
	f.Settle(t)
	main, sub = f.allLogs(t, c.Main), f.allLogs(t, adID)
	testutil.Eq(t, "main blueprint logs", main.Total, 50)
	testutil.Eq(t, "sub blueprint logs", sub.Total, 50)
	testutil.Eq(t, "oldest kept on the main blueprint", slices.Contains(tasks(main), oldest), false)
	testutil.Eq(t, "oldest kept on the sub blueprint", slices.Contains(tasks(sub), oldest), false)
	testutil.Eq(t, "same executions on both", tasks(sub), tasks(main))
}

// 记录页按蓝图筛选（contracts/http-ui.md：through_blueprint、recorded_in_blueprint，值是蓝图 ID）：
// 经过甲、乙（甲里有记录节点）、只经过乙、都没经过的三条执行，各筛选只列对应的那几条。
func TestRecordsFilterByBlueprint(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	a := bp.Sub("a", bp.Message).Name("甲").Chain(bp.Record())
	b := bp.Sub("b", bp.Message).Name("乙").Chain(bp.AddLabels("in_b"))
	c := f.commit(t, bp.Chain(bp.Message, bp.Record(),
		bp.Switch(
			bp.Branch("ab", "", `evt.message.text == "甲乙"`, bp.Call("a"), bp.Call("b")),
			bp.Branch("b", "", `evt.message.text == "乙"`, bp.Call("b")),
		)), a, b)
	aID, bID := c.Blueprints["a"], c.Blueprints["b"]

	f.post("甲乙")
	both := f.recordN(t, 1).ID
	f.post("乙")
	onlyB := f.recordN(t, 2).ID
	f.post("都不")
	neither := f.recordN(t, 3).ID
	testutil.Eq(t, "record blueprints through both", f.recordBlueprints(t, both), []recordBP{{aID, true}, {bID, false}})
	testutil.Eq(t, "record blueprints through b", f.recordBlueprints(t, onlyB), []recordBP{{bID, false}})
	testutil.Eq(t, "record blueprints through neither", f.recordBlueprints(t, neither), []recordBP{})

	cases := []struct {
		name, query string
		want        []int64
	}{
		{"no filter", "", []int64{neither, onlyB, both}},
		{"through a", "?through_blueprint=" + strconv.FormatInt(aID, 10), []int64{both}},
		{"through b", "?through_blueprint=" + strconv.FormatInt(bID, 10), []int64{onlyB, both}},
		{"recorded in a", "?recorded_in_blueprint=" + strconv.FormatInt(aID, 10), []int64{both}},
		{"recorded in b", "?recorded_in_blueprint=" + strconv.FormatInt(bID, 10), []int64{}},
	}
	for _, cs := range cases {
		ids, total := f.listRecordIDs(t, cs.query)
		testutil.Eq(t, cs.name+": records", ids, cs.want)
		testutil.Eq(t, cs.name+": total", total, int64(len(cs.want)))
	}
}

// US6 场景 12：执行记录指着的提交里子蓝图的版本没了，记录详情照样带着每一步（侧边面板只用执行链）。清理不会
// 删掉有执行记录指着的提交（data-model §5.2），这里直接删掉那张子蓝图的提交项和版本行来造出这种状态。
func TestUS6_S12_RecordStepsSurviveACleanedVersion(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	ad := bp.Sub("ad", bp.Message).Name("广告检测").Chain(bp.AddLabels("in_sub"))
	c := f.commit(t, bp.Chain(bp.Message, bp.Call("ad"), bp.Record()), ad)
	adID := c.Blueprints["ad"]

	f.post("你好")
	before := f.recordN(t, 1)
	wantWalk := []string{"main/message/ok", "main/call1/ok", "ad/start/ok", "ad/l1/ok", "main/r1/ok"}
	testutil.Eq(t, "walked before the cleanup", walked(before.Trace), wantWalk)

	if err := f.DB.Where("blueprint_id = ?", adID).Delete(&store.BlueprintCommitItem{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.DB.Where("blueprint_id = ?", adID).Delete(&store.BlueprintVersion{}).Error; err != nil {
		t.Fatal(err)
	}
	var left int64
	if err := f.DB.Model(&store.BlueprintVersion{}).Where("blueprint_id = ?", adID).Count(&left).Error; err != nil {
		t.Fatal(err)
	}
	testutil.Eq(t, "sub blueprint versions after the cleanup", left, int64(0))

	after := testutil.Do[recView](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "records", strconv.FormatInt(before.ID, 10)), nil, http.StatusOK)
	testutil.Eq(t, "walked after the cleanup", walked(after.Trace), wantWalk)
	testutil.Eq(t, "sub frame after the cleanup", callFrameBP(t, after.Trace, "call1"),
		records.FrameBlueprint{ID: adID, Key: "ad", Name: "广告检测", Version: 1})
}

// contracts/http-ui.md 只给 GET /records 加了 through_blueprint、recorded_in_blueprint；删除记录和导出的 filter 没有
// 这两个字段。带着它们调用必须整体拒绝（422 unexpected property、指向这个字段），不能忽略掉按其它条件删 / 导出：
// 拒绝之后两条记录都还在，什么都没导出。对照：filter 里只放已有的字段照常生效（{} 预览数到两条、按事件删掉两条）。
func TestRecordDeleteAndExportRefuseTheBlueprintFilters(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	a := bp.Sub("a", bp.Message).Name("甲").Chain(bp.Record())
	c := f.commit(t, bp.Chain(bp.Message, bp.Record(),
		bp.Switch(bp.Branch("ta", "", `evt.message.text == "甲"`, bp.Call("a")))), a)
	aID := c.Blueprints["a"]
	f.post("甲")
	through := f.recordN(t, 1).ID
	f.post("不经过")
	other := f.recordN(t, 2).ID
	all := map[string]any{"mode": "all"}
	type fieldErr struct {
		Message  string `json:"message"`
		Location string `json:"location"`
	}
	refused := func(t *testing.T, r *testutil.Resp) []fieldErr {
		t.Helper()
		var e struct {
			Errors []fieldErr `json:"errors"`
		}
		r.MustStatus(t, http.StatusUnprocessableEntity).JSON(t, &e)
		return e.Errors
	}

	for _, field := range []string{"through_blueprint", "recorded_in_blueprint"} {
		filter := map[string]any{field: aID}
		want := []fieldErr{{"unexpected property", "body.filter." + field}}
		testutil.Eq(t, "delete with "+field, refused(t, f.owner.Post(t, testutil.GroupPath(f.g.ID, "records", "delete"),
			map[string]any{"filter": filter, "max_id": other})), want)
		testutil.Eq(t, "export preview with "+field, refused(t, f.owner.Post(t, testutil.GroupPath(f.g.ID, "record-exports", "preview"),
			map[string]any{"filter": filter, "limit": all})), want)
		testutil.Eq(t, "export with "+field, refused(t, f.owner.Post(t, testutil.GroupPath(f.g.ID, "record-exports"),
			map[string]any{"filter": filter, "limit": all})), want)
	}
	ids, total := f.listRecordIDs(t, "")
	testutil.Eq(t, "records after the refusals", ids, []int64{other, through})
	testutil.Eq(t, "total after the refusals", total, int64(2))
	exports := testutil.Do[struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "record-exports"), nil, http.StatusOK)
	testutil.Eq(t, "exports after the refusals", len(exports.Items), 0)

	type preview struct {
		Matched    int64 `json:"matched"`
		WillExport int64 `json:"will_export"`
	}
	testutil.Eq(t, "export preview of {}", testutil.Do[preview](t, f.owner, http.MethodPost, testutil.GroupPath(f.g.ID, "record-exports", "preview"),
		map[string]any{"filter": map[string]any{}, "limit": all}, http.StatusOK), preview{2, 2})
	type deleted struct {
		Deleted   int   `json:"deleted"`
		Remaining int64 `json:"remaining"`
	}
	testutil.Eq(t, "delete by event", testutil.Do[deleted](t, f.owner, http.MethodPost, testutil.GroupPath(f.g.ID, "records", "delete"),
		map[string]any{"filter": map[string]any{"event": "message"}, "max_id": other}, http.StatusOK), deleted{2, 0})
	ids, _ = f.listRecordIDs(t, "")
	testutil.Eq(t, "records after deleting by event", ids, []int64{})
}
