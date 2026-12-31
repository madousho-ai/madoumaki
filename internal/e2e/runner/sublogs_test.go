//go:build integration

package runner_test

import (
	"cmp"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

// chkSub is a sub blueprint with a required text input p: with p "safe" it ends at g; with any other p it
// goes on to rx, which uses the message text as a regular expression, so a message "(" fails rx and a
// message "x" passes it. Two calls with different p leave segments of different lengths.
func chkSub(key, name string) bp.Blueprint {
	return bp.Sub(key, bp.Message, bp.PlainInput("p", bp.TypeText).Required()).Name(name).
		Chain(bp.Condition(`input.p == "safe"`).Ref("g").Else(bp.Condition(`"x" matches evt.message.text`).Ref("rx")))
}

func subLogID(task string, bpID int64) string { return task + "-" + strconv.FormatInt(bpID, 10) }

func sortedCounts(cs []failedCount) []failedCount {
	slices.SortFunc(cs, func(a, b failedCount) int { return cmp.Compare(a.BlueprintID, b.BlueprintID) })
	return cs
}

// execution.md §5、US6 场景 8：开着调试的子蓝图被调用两次，两段按调用顺序拼进一份日志（第一段短、第二段长，
// 拼反了就看得出来）；整次执行 ok、没有段被接住 → debug，失败数不变。其中一段失败被「失败」输出接住 →
// 同一份日志改按 failed 留、计入这张子蓝图的失败数；主蓝图没有日志。
func TestDebugSubBlueprintLogKeepsItsCallsInOrderAndTurnsFailedWhenOneIsCaught(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Call("chk").Const("i_p", "safe"),
		bp.Call("chk").Const("i_p", "risky").Failed(bp.AddLabels("caught"), bp.Record()),
		bp.AddLabels("fine"), bp.Record(),
	), chkSub("chk", "检查"))
	chkID := c.Blueprints["chk"]
	f.setDebug(t, chkID)

	f.post("x")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "outcome when nothing fails", tr.Outcome, records.OutcomeOK)
	logs := waitTraces(t, f.owner, f.g.ID, chkID, 1)
	f.Settle(t)
	got := viewLog(logs.Items[0])
	got.Outcome = ""
	testutil.Eq(t, "sub log when nothing fails", got, logView{ID: subLogID(tr.Task, chkID), Task: tr.Task, KeptFor: records.KeptForDebug})
	testutil.Eq(t, "sub log steps when nothing fails", walked(f.log(t, chkID, subLogID(tr.Task, chkID))),
		[]string{"chk/start/ok", "chk/g/ok", "chk/start/ok", "chk/g/ok", "chk/rx/ok"})
	testutil.Eq(t, "failure counts when nothing fails", f.failedCounts(t), []failedCount{})

	f.post("(")
	tr = f.recordTrace(t, 2)
	testutil.Eq(t, "outcome when caught", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "labels when caught", tr.Labels, []string{"caught"})
	logs = waitTraces(t, f.owner, f.g.ID, chkID, 2)
	f.Settle(t)
	testutil.Eq(t, "sub logs when caught", f.logs(t, chkID).Total, 2)
	got = viewLog(logs.Items[0])
	got.Outcome = ""
	testutil.Eq(t, "sub log when caught", got,
		logView{ID: subLogID(tr.Task, chkID), Task: tr.Task, KeptFor: records.KeptForFailed, FailedNode: "rx", FailedBlueprint: "chk"})
	testutil.Eq(t, "sub log steps when caught", walked(f.log(t, chkID, subLogID(tr.Task, chkID))),
		[]string{"chk/start/ok", "chk/g/ok", "chk/start/ok", "chk/g/ok", "chk/rx/failed"})
	testutil.Eq(t, "failure counts when caught", f.failedCounts(t), []failedCount{{BlueprintID: chkID, Count: 1}})
	testutil.Eq(t, "main blueprint logs", f.logs(t, c.Main).Total, 0)
}

// execution.md §5：没开调试的子蓝图只留被接住的那段。这里被接住的是第一次调用，第二次调用（走到 g 就结束）
// 不进日志；对照：都没失败时不写日志、失败数不变。
func TestSubBlueprintWithoutDebugLogsOnlyTheCaughtCall(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Call("chk").Const("i_p", "risky").Failed(bp.Join("call2")),
		bp.Call("chk").Const("i_p", "safe").Ref("call2"),
		bp.AddLabels("done"), bp.Record(),
	), chkSub("chk", "检查"))
	chkID := c.Blueprints["chk"]

	f.post("(")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "outcome", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "path", walked(tr), []string{"main/message/ok",
		"main/call1/ok", "chk/start/ok", "chk/g/ok", "chk/rx/failed",
		"main/call2/ok", "chk/start/ok", "chk/g/ok",
		"main/l1/ok", "main/r1/ok"})
	logs := waitTraces(t, f.owner, f.g.ID, chkID, 1)
	f.Settle(t)
	testutil.Eq(t, "sub logs", f.logs(t, chkID).Total, 1)
	got := viewLog(logs.Items[0])
	got.Outcome = ""
	testutil.Eq(t, "sub log", got,
		logView{ID: subLogID(tr.Task, chkID), Task: tr.Task, KeptFor: records.KeptForFailed, FailedNode: "rx", FailedBlueprint: "chk"})
	testutil.Eq(t, "sub log steps", walked(f.log(t, chkID, subLogID(tr.Task, chkID))),
		[]string{"chk/start/ok", "chk/g/ok", "chk/rx/failed"})
	testutil.Eq(t, "failure counts", f.failedCounts(t), []failedCount{{BlueprintID: chkID, Count: 1}})
	testutil.Eq(t, "main blueprint logs", f.logs(t, c.Main).Total, 0)

	f.post("x")
	tr = f.recordTrace(t, 2)
	testutil.Eq(t, "outcome when nothing fails", tr.Outcome, records.OutcomeOK)
	f.Settle(t)
	testutil.Eq(t, "sub logs when nothing fails", f.logs(t, chkID).Total, 1)
	testutil.Eq(t, "failure counts when nothing fails", f.failedCounts(t), []failedCount{{BlueprintID: chkID, Count: 1}})
}

// 整次执行中止（总时限）：契约 §5 只给「整次执行正常结束」时被接住的失败留子蓝图日志，没说中止时开着调试的
// 子蓝图怎么写。实现者的读法（待裁定）：开着调试的 chk 照写一份 debug（它被接住的那段在里面，但不按失败写、
// 不计失败数）；没开调试、同样被接住的 chk2 不写；只有主蓝图按失败写、计一次失败。主蓝图那份在列表上的失败
// 节点和摘要同一口径（records.FailedStep）：是子蓝图 ask 里真正超时的 d1，不是调用节点 call3，也不是前面被接住的
// chk / chk2。对照：同样两段被接住而整次执行 ok → chk、chk2 都按 failed 写、各计一次。
func TestAbortedExecutionKeepsTheDebugSubBlueprintLogAsDebugAndCountsNoCaughtFailure(t *testing.T) {
	t.Parallel()
	f := startCall(t, func(o *runner.Options) { o.TaskTimeout = time.Second })
	up, pre := f.PlatformUpstream(t, "plat", fakellm.ProtocolJev, f.llm.JevURL(), fakellm.Key, "jev-latest")
	ask := bp.Sub("ask", bp.Message).Name("问").Chain(bp.Decision(bp.Platform(up, pre), bp.YesNo("spam", "垃圾?")))
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Call("chk").Const("i_p", "risky").Failed(bp.Join("call2")),
		bp.Call("chk2").Const("i_p", "risky").Ref("call2").Failed(bp.Join("call3")),
		bp.Call("ask").Ref("call3"),
		bp.AddLabels("after"),
	), chkSub("chk", "检查"), chkSub("chk2", "检查二"), ask)
	chkID, chk2ID, askID := c.Blueprints["chk"], c.Blueprints["chk2"], c.Blueprints["ask"]
	f.setDebug(t, chkID)

	arrived := make(chan struct{}, 1)
	f.llm.Script(fakellm.Step{Delay: 30 * time.Second, Arrived: arrived})
	f.post("(")
	select {
	case <-arrived:
	case <-time.After(waitFor):
		t.Fatal("the decision request never reached fakellm")
	}
	mainLogs := waitTraces(t, f.owner, f.g.ID, c.Main, 1)
	task := mainLogs.Items[0].Task
	testutil.Eq(t, "main log", viewLog(mainLogs.Items[0]),
		logView{ID: task, Task: task, Outcome: records.OutcomeAborted, KeptFor: records.KeptForFailed, FailedNode: "d1", FailedBlueprint: "ask"})
	testutil.Eq(t, "main log path", walked(f.log(t, c.Main, task)), []string{"main/message/ok",
		"main/call1/ok", "chk/start/ok", "chk/g/ok", "chk/rx/failed",
		"main/call2/ok", "chk2/start/ok", "chk2/g/ok", "chk2/rx/failed",
		"main/call3/failed", "ask/start/ok", "ask/d1/failed"})
	chkLogs := waitTraces(t, f.owner, f.g.ID, chkID, 1)
	f.Settle(t)
	testutil.Eq(t, "chk logs when aborted", f.logs(t, chkID).Total, 1)
	got := viewLog(chkLogs.Items[0])
	got.Outcome = ""
	testutil.Eq(t, "chk log when aborted", got,
		logView{ID: subLogID(task, chkID), Task: task, KeptFor: records.KeptForDebug, FailedNode: "rx", FailedBlueprint: "chk"})
	testutil.Eq(t, "chk log steps when aborted", walked(f.log(t, chkID, subLogID(task, chkID))),
		[]string{"chk/start/ok", "chk/g/ok", "chk/rx/failed"})
	testutil.Eq(t, "chk2 logs when aborted", f.logs(t, chk2ID).Total, 0)
	testutil.Eq(t, "ask logs when aborted", f.logs(t, askID).Total, 0)
	testutil.Eq(t, "failure counts when aborted", f.failedCounts(t), []failedCount{{BlueprintID: c.Main, Count: 1}})

	f.post("(")
	chkLogs = waitTraces(t, f.owner, f.g.ID, chkID, 2)
	chk2Logs := waitTraces(t, f.owner, f.g.ID, chk2ID, 1)
	f.Settle(t)
	task = chkLogs.Items[0].Task
	got = viewLog(chkLogs.Items[0])
	got.Outcome = ""
	testutil.Eq(t, "chk log when ok", got,
		logView{ID: subLogID(task, chkID), Task: task, KeptFor: records.KeptForFailed, FailedNode: "rx", FailedBlueprint: "chk"})
	got = viewLog(chk2Logs.Items[0])
	got.Outcome = ""
	testutil.Eq(t, "chk2 log when ok", got,
		logView{ID: subLogID(task, chk2ID), Task: task, KeptFor: records.KeptForFailed, FailedNode: "rx", FailedBlueprint: "chk2"})
	testutil.Eq(t, "main logs when ok", f.logs(t, c.Main).Total, 1)
	testutil.Eq(t, "failure counts when ok", sortedCounts(f.failedCounts(t)), sortedCounts([]failedCount{
		{BlueprintID: c.Main, Count: 1}, {BlueprintID: chkID, Count: 1}, {BlueprintID: chk2ID, Count: 1},
	}))
}

// 列表的失败节点和摘要同一口径（records.FailedStep）：主蓝图开调试、子蓝图里的失败被「失败」输出接住、整次执行
// ok → 主蓝图那份 debug 日志在列表上没有失败节点；对照：同一张图 failed 不接 → 整次执行 failed，失败节点是子蓝图里
// 出错的 rx，不是调用节点。
func TestMainDebugLogListsNoFailedNodeForACaughtFailure(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		call bp.Node
		want func(task string) logView
		path []string
	}{
		{"caught", bp.Call("chk").Const("i_p", "risky").Failed(bp.Join("call2")),
			func(task string) logView {
				return logView{ID: task, Task: task, Outcome: records.OutcomeOK, KeptFor: records.KeptForDebug}
			},
			[]string{"main/message/ok", "main/call1/ok", "chk/start/ok", "chk/g/ok", "chk/rx/failed",
				"main/call2/ok", "chk2/start/ok", "chk2/g/ok"}},
		{"not caught", bp.Call("chk").Const("i_p", "risky"),
			func(task string) logView {
				return logView{ID: task, Task: task, Outcome: records.OutcomeFailed, KeptFor: records.KeptForFailed, FailedNode: "rx", FailedBlueprint: "chk"}
			},
			[]string{"main/message/ok", "main/call1/ok", "chk/start/ok", "chk/g/ok", "chk/rx/failed"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := startCall(t, nil)
			c := f.commit(t, bp.Chain(bp.Message, tc.call, bp.Call("chk2").Const("i_p", "safe").Ref("call2")),
				chkSub("chk", "检查"), chkSub("chk2", "检查二"))
			f.debugMain(t, c.Main)

			f.post("(")
			logs := waitTraces(t, f.owner, f.g.ID, c.Main, 1)
			task := logs.Items[0].Task
			testutil.Eq(t, "main log", viewLog(logs.Items[0]), tc.want(task))
			testutil.Eq(t, "main log path", walked(f.log(t, c.Main, task)), tc.path)
		})
	}
}
