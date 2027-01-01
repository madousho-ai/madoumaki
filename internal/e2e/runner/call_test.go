//go:build integration

package runner_test

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

// callFixture serves a group with a member whose messages run the main blueprint.
type callFixture struct {
	*testutil.AppEnv

	llm   *fakellm.Server
	g     testutil.ServedGroup
	owner *testutil.Client
}

func startCall(t *testing.T, tune func(*runner.Options)) *callFixture {
	t.Helper()
	f := &callFixture{llm: fakellm.New(t)}
	f.AppEnv = testutil.StartApp(t, testutil.AppOptions{LLM: f.llm, TuneRunner: tune})
	f.g = f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Members: []int64{memberID}})
	f.owner = f.Login(t, ownerID)
	return f
}

func (f *callFixture) commit(t *testing.T, main blueprint.Graph, subs ...bp.Blueprint) bp.Committed {
	t.Helper()
	return bp.Commit(t, f, bp.Set{Group: f.g.ID, By: ownerID, Main: main, Subs: subs})
}

func (f *callFixture) debugMain(t *testing.T, mainID int64) {
	t.Helper()
	f.owner.Patch(t, testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(mainID, 10)), map[string]any{"debug": true}).
		MustStatus(t, http.StatusOK)
}

func newMsgID() int {
	msgSeq.Lock()
	defer msgSeq.Unlock()
	nextID++
	return nextID
}

// post sends text as the member and returns the message ID.
func (f *callFixture) post(text string) int {
	id := newMsgID()
	f.TG.PushGroupMessage(f.g.ChatID, models.Message{ID: id, From: &models.User{ID: memberID, FirstName: "Mem"}, Text: text})
	return id
}

// postReply sends text as the member, replying to an earlier message of another user; it returns the
// IDs of the reply and of the replied-to message.
func (f *callFixture) postReply(text string) (id, orig int) {
	id, orig = newMsgID(), newMsgID()
	fg, _ := f.TG.Group(f.g.ChatID)
	f.TG.PushGroupMessage(f.g.ChatID, models.Message{ID: id, From: &models.User{ID: memberID, FirstName: "Mem"}, Text: text,
		ReplyToMessage: &models.Message{ID: orig, Date: int(time.Now().Unix()) - 30, From: &models.User{ID: strangerID, FirstName: "Ann"},
			Text: "原消息", Chat: models.Chat{ID: f.g.ChatID, Type: models.ChatTypeSupergroup, Title: fg.Title}}})
	return id, orig
}

// recordTrace waits for the group's n-th execution record and returns its trace.
func (f *callFixture) recordTrace(t *testing.T, n int) records.Trace {
	t.Helper()
	rs := f.WaitRecords(t, f.g.ID, n, waitFor)
	return record(t, f.owner, f.g.ID, rs[n-1].ID).Trace
}

func (f *callFixture) logs(t *testing.T, bpID int64) tracePage {
	t.Helper()
	return testutil.Do[tracePage](t, f.owner, http.MethodGet,
		testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(bpID, 10), "traces"), nil, http.StatusOK)
}

func (f *callFixture) log(t *testing.T, bpID int64, id string) records.Trace {
	t.Helper()
	return testutil.Do[struct {
		Trace records.Trace `json:"trace"`
	}](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "blueprints", strconv.FormatInt(bpID, 10), "traces", id), nil, http.StatusOK).Trace
}

type failedCount struct {
	BlueprintID int64 `json:"blueprint_id"`
	Count       int   `json:"count"`
}

// failedCounts are the failure counts shown per blueprint; a blueprint without failures is absent.
func (f *callFixture) failedCounts(t *testing.T) []failedCount {
	t.Helper()
	return testutil.Do[struct {
		Items []failedCount `json:"items"`
	}](t, f.owner, http.MethodGet, testutil.GroupPath(f.g.ID, "failed-traces"), nil, http.StatusOK).Items
}

// sent are the texts the bot sent to the group, in order.
func (f *callFixture) sent() []string {
	out := []string{}
	for _, c := range f.TG.Calls("sendMessage", f.g.ChatID) {
		out = append(out, c.Params["text"])
	}
	return out
}

// logView is the part of a temporary execution log's list entry these tests pin.
type logView struct {
	ID, Task, Outcome, KeptFor  string
	FailedNode, FailedBlueprint string
}

func viewLog(s records.TraceSummary) logView {
	v := logView{ID: s.ID, Task: s.Task, Outcome: s.Outcome, KeptFor: s.KeptFor}
	if s.FailedNode != nil {
		v.FailedNode = *s.FailedNode
	}
	if s.FailedBlueprint != nil {
		v.FailedBlueprint = *s.FailedBlueprint
	}
	return v
}

// stepView is a step without its timing and per-kind details: which node ran, how it ended, what its data
// inputs read and, for a call node, how the call ended and the frame it ran.
type stepView struct {
	Node, Kind, Status, Port string
	Error                    *records.StepError
	Inputs                   map[string]records.StepInput
	Call                     *callView
}

type callView struct {
	End   string
	Frame *frameView
}

type frameView struct {
	Blueprint records.FrameBlueprint
	Inputs    map[string]records.InputGot
	Steps     []stepView
}

func viewFrame(fr records.Frame) frameView {
	v := frameView{Blueprint: fr.Blueprint, Steps: []stepView{}}
	if len(fr.Inputs) > 0 {
		v.Inputs = fr.Inputs
	}
	for _, s := range fr.Steps {
		sv := stepView{Node: s.NodeID, Kind: s.Kind, Status: s.Status, Error: s.Error}
		if s.Port != nil {
			sv.Port = *s.Port
		}
		if len(s.Inputs) > 0 {
			sv.Inputs = s.Inputs
		}
		if s.Call != nil {
			sv.Call = &callView{End: s.Call.End}
			if s.Call.Frame != nil {
				fv := viewFrame(*s.Call.Frame)
				sv.Call.Frame = &fv
			}
		}
		v.Steps = append(v.Steps, sv)
	}
	return v
}

// walked is every step of a trace in execution order as blueprint key/node/status, via records.Walk.
func walked(tr records.Trace) []string {
	out := []string{}
	records.Walk(tr, func(b records.FrameBlueprint, s records.Step) {
		out = append(out, b.Key+"/"+s.NodeID+"/"+s.Status)
	})
	return out
}

func mainBP(c bp.Committed, version int) records.FrameBlueprint {
	return records.FrameBlueprint{ID: c.Main, Key: "main", Name: "主蓝图", Version: version}
}

func subBP(c bp.Committed, key, name string, version int) records.FrameBlueprint {
	return records.FrameBlueprint{ID: c.Blueprints[key], Key: key, Name: name, Version: version}
}

func step(node, kind, port string) stepView {
	return stepView{Node: node, Kind: kind, Status: records.StatusOK, Port: port}
}

func (s stepView) in(inputs map[string]records.StepInput) stepView { s.Inputs = inputs; return s }

func (s stepView) called(end string, fr *frameView) stepView {
	s.Call = &callView{End: end, Frame: fr}
	return s
}

func (s stepView) failed(e records.StepError) stepView {
	s.Status, s.Error = records.StatusFailed, &e
	return s
}

var (
	srcStep   = step("message", "event_source", "out")
	startStep = step("start", "start", "out")
)

func refIn(path, snapshot string) records.StepInput {
	return records.StepInput{Ref: path, Got: records.InputGot{Snapshot: snapshot}}
}

func constIn(raw string, v any) records.StepInput {
	return records.StepInput{Const: []byte(raw), Got: records.InputGot{Value: v}}
}

var actionFailed = records.StepError{Category: runner.CategoryAction, Reason: "telegram_unavailable"}

// E4 子蓝图走到头：回到主蓝图，从调用节点的 out 接着走；调用步骤 end=returned，带子蓝图的帧（蓝图、
// 普通输入取到的、帧里的步骤），子蓝图和主蓝图各加的标签合并进同一条执行记录。
func TestE4_SubBlueprintRunOffTheEndReturnsToOut(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	ad := bp.Sub("ad", bp.Message, bp.PlainInput("target", bp.TypeMessage).Required()).Name("广告检测").
		Chain(bp.AddLabels("in_sub"))
	c := f.commit(t, bp.Chain(bp.Message, bp.Call("ad").Input("i_target", "evt.message"), bp.AddLabels("after"), bp.Record()), ad)

	msg := f.post("你好")
	tr := f.recordTrace(t, 1)

	testutil.Eq(t, "snapshot message", tr.Snapshot.Message.ID, msg)
	testutil.Eq(t, "outcome", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "labels", tr.Labels, []string{"in_sub", "after"})
	testutil.Eq(t, "recorded", tr.Recorded, []records.RecordedAt{{Blueprint: "main", Node: "r1"}})
	testutil.Eq(t, "main frame", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").in(map[string]records.StepInput{"i_target": refIn("evt.message", "message")}).
			called(records.CallReturned, &frameView{
				Blueprint: subBP(c, "ad", "广告检测", 1),
				Inputs:    map[string]records.InputGot{"target": {Snapshot: "message"}},
				Steps:     []stepView{startStep, step("l1", "add_labels", "out")},
			}),
		step("l1", "add_labels", "out"),
		step("r1", "record_sink", "out"),
	}})
	testutil.Eq(t, "walked", walked(tr), []string{"main/message/ok", "main/call1/ok", "ad/start/ok", "ad/l1/ok", "main/l1/ok", "main/r1/ok"})
}

// E5 子蓝图走到停止节点：调用节点后面的都不执行，整次执行 ok，调用步骤 end=stopped、不走任何输出；
// 对照：同一张子蓝图这次没走到停止节点，主蓝图照常从 out 接着走。
func TestE5_StopNodeInSubBlueprintEndsTheRun(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	gate := bp.Sub("gate", bp.Message).Name("闸").Chain(
		bp.Record(),
		bp.Condition(`evt.message.text == "停"`).Else(bp.AddLabels("went_on")),
		bp.Stop(),
	)
	c := f.commit(t, bp.Chain(bp.Message, bp.Call("gate"), bp.AddLabels("after"), bp.SendMessage("后面", 0)), gate)
	gateBP := subBP(c, "gate", "闸", 1)

	f.post("停")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "outcome when stopped", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "labels when stopped", tr.Labels, []string{})
	testutil.Eq(t, "recorded when stopped", tr.Recorded, []records.RecordedAt{{Blueprint: "gate", Node: "r1"}})
	testutil.Eq(t, "main frame when stopped", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "").called(records.CallStopped, &frameView{Blueprint: gateBP, Steps: []stepView{
			startStep, step("r1", "record_sink", "out"), step("c1", "condition", "yes"), step("s1", "stop", ""),
		}}),
	}})
	f.Settle(t)
	testutil.Eq(t, "sent when stopped", f.sent(), []string{})

	f.post("走")
	tr = f.recordTrace(t, 2)
	testutil.Eq(t, "outcome when returned", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "labels when returned", tr.Labels, []string{"went_on", "after"})
	testutil.Eq(t, "main frame when returned", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").called(records.CallReturned, &frameView{Blueprint: gateBP, Steps: []stepView{
			startStep, step("r1", "record_sink", "out"), step("c1", "condition", "no"), step("l1", "add_labels", "out"),
		}}),
		step("l1", "add_labels", "out"),
		step("a1", "send_message", "out"),
	}})
	f.Settle(t)
	testutil.Eq(t, "sent when returned", f.sent(), []string{"后面"})
}

// E6 子蓝图里节点失败、调用节点的 failed 接了：走 failed，整次执行 ok；子蓝图留一份临时执行日志
// （ID {任务}-{子蓝图 ID}，事件快照 + 它失败的那段，不带主蓝图的步骤），它的失败数 +1，主蓝图没有
// 临时执行日志、失败数不变。对照：同一张子蓝图没失败时走 out，失败数不再增加。
func TestE6_FailureCaughtByFailedOutputIsLoggedOnTheSubBlueprint(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	del := bp.Sub("del", bp.Message).Name("删").Chain(bp.Delete())
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Call("del").Failed(bp.AddLabels("caught"), bp.Record()),
		bp.AddLabels("fine"), bp.Record(),
	), del)
	delID := c.Blueprints["del"]
	delBP := subBP(c, "del", "删", 1)

	f.TG.FailNext("deleteMessage", f.g.ChatID, 1, http.StatusInternalServerError, 0)
	msg := f.post("删不掉")
	tr := f.recordTrace(t, 1)
	failedDelete := step("a1", "delete_message", "").in(map[string]records.StepInput{"message": refIn("evt.message", "message")}).failed(actionFailed)
	testutil.Eq(t, "outcome when caught", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "labels when caught", tr.Labels, []string{"caught"})
	testutil.Eq(t, "main frame when caught", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "failed").called(records.CallFailed, &frameView{Blueprint: delBP, Steps: []stepView{startStep, failedDelete}}),
		step("l1", "add_labels", "out"),
		step("r1", "record_sink", "out"),
	}})

	waitTraces(t, f.owner, f.g.ID, delID, 1)
	f.Settle(t)
	subLogs := f.logs(t, delID)
	testutil.Eq(t, "sub blueprint logs", len(subLogs.Items), 1)
	got := viewLog(subLogs.Items[0])
	// The outcome of a sub blueprint's own log is not in the contract; only what drives its failure count is pinned.
	got.Outcome = ""
	wantID := tr.Task + "-" + strconv.FormatInt(delID, 10)
	testutil.Eq(t, "sub blueprint log", got, logView{ID: wantID, Task: tr.Task, KeptFor: records.KeptForFailed, FailedNode: "a1", FailedBlueprint: "del"})
	subTr := f.log(t, delID, wantID)
	testutil.Eq(t, "sub log snapshot message", subTr.Snapshot.Message.ID, msg)
	testutil.Eq(t, "sub log steps", walked(subTr), []string{"del/start/ok", "del/a1/failed"})
	testutil.Eq(t, "main blueprint logs", f.logs(t, c.Main).Total, 0)
	testutil.Eq(t, "failure counts when caught", f.failedCounts(t), []failedCount{{BlueprintID: delID, Count: 1}})

	f.post("删得掉")
	tr = f.recordTrace(t, 2)
	testutil.Eq(t, "outcome when the sub blueprint succeeds", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "labels when the sub blueprint succeeds", tr.Labels, []string{"fine"})
	testutil.Eq(t, "main frame when the sub blueprint succeeds", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").called(records.CallReturned, &frameView{Blueprint: delBP, Steps: []stepView{
			startStep, step("a1", "delete_message", "out").in(map[string]records.StepInput{"message": refIn("evt.message", "message")}),
		}}),
		step("l2", "add_labels", "out"),
		step("r2", "record_sink", "out"),
	}})
	f.Settle(t)
	testutil.Eq(t, "sub blueprint logs after a success", f.logs(t, delID).Total, 1)
	testutil.Eq(t, "main blueprint logs after a success", f.logs(t, c.Main).Total, 0)
	testutil.Eq(t, "failure counts after a success", f.failedCounts(t), []failedCount{{BlueprintID: delID, Count: 1}})
}

// E7 同上但 failed 没接：整次执行 failed，主蓝图一份整条路的临时执行日志（ID = 任务 ID），子蓝图不另留，
// 失败数记在主蓝图上；调用节点后面的不执行。对照：没失败时走 out、照常留执行记录。
func TestE7_UncaughtSubBlueprintFailureFailsTheRun(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	del := bp.Sub("del", bp.Message).Name("删").Chain(bp.Delete())
	c := f.commit(t, bp.Chain(bp.Message, bp.Call("del"), bp.AddLabels("after"), bp.Record()), del)
	delID := c.Blueprints["del"]
	delBP := subBP(c, "del", "删", 1)

	f.TG.FailNext("deleteMessage", f.g.ChatID, 1, http.StatusInternalServerError, 0)
	msg := f.post("删不掉")
	mainLogs := waitTraces(t, f.owner, f.g.ID, c.Main, 1)
	f.Settle(t)
	testutil.Eq(t, "main blueprint logs", f.logs(t, c.Main).Total, 1)
	task := mainLogs.Items[0].Task
	testutil.Eq(t, "main blueprint log", viewLog(mainLogs.Items[0]),
		logView{ID: task, Task: task, Outcome: records.OutcomeFailed, KeptFor: records.KeptForFailed, FailedNode: "a1", FailedBlueprint: "del"})
	tr := f.log(t, c.Main, task)
	testutil.Eq(t, "log snapshot message", tr.Snapshot.Message.ID, msg)
	testutil.Eq(t, "log outcome", tr.Outcome, records.OutcomeFailed)
	testutil.Eq(t, "log main frame", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "failed").called(records.CallFailed, &frameView{Blueprint: delBP, Steps: []stepView{
			startStep,
			step("a1", "delete_message", "").in(map[string]records.StepInput{"message": refIn("evt.message", "message")}).failed(actionFailed),
		}}),
	}})
	testutil.Eq(t, "records when failed", recordCount(t, f.AppEnv, f.g.ID), 0)
	testutil.Eq(t, "sub blueprint logs", f.logs(t, delID).Total, 0)
	testutil.Eq(t, "failure counts", f.failedCounts(t), []failedCount{{BlueprintID: c.Main, Count: 1}})

	f.post("删得掉")
	tr = f.recordTrace(t, 1)
	testutil.Eq(t, "outcome when the sub blueprint succeeds", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "labels when the sub blueprint succeeds", tr.Labels, []string{"after"})
	f.Settle(t)
	testutil.Eq(t, "main blueprint logs after a success", f.logs(t, c.Main).Total, 1)
	testutil.Eq(t, "failure counts after a success", f.failedCounts(t), []failedCount{{BlueprintID: c.Main, Count: 1}})
}

// E8 直通开着：调用节点不进子蓝图、不取输入，步骤 end=bypassed、没有帧，走 out；同一张子蓝图的另一个
// 调用节点不受影响；直通不生成提交。对照：关掉直通后照常进子蓝图。
func TestE8_BypassSkipsTheSubBlueprint(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	ad := bp.Sub("ad", bp.Message, bp.PlainInput("target", bp.TypeMessage).Required()).Name("广告检测").
		Chain(bp.AddLabels("in_sub"))
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Call("ad").Input("i_target", "evt.message"),
		bp.Call("ad").Input("i_target", "evt.message"),
		bp.AddLabels("after"), bp.Record(),
	), ad)
	head := f.HeadCommitID(t, f.g.ID)
	adBP := subBP(c, "ad", "广告检测", 1)
	target := map[string]records.StepInput{"i_target": refIn("evt.message", "message")}
	entered := &frameView{Blueprint: adBP, Inputs: map[string]records.InputGot{"target": {Snapshot: "message"}},
		Steps: []stepView{startStep, step("l1", "add_labels", "out")}}
	ran := step("call2", "call_blueprint", "out").in(target).called(records.CallReturned, entered)

	bp.Bypass(t, f, f.g.ID, "call1", true, ownerID)
	testutil.Eq(t, "head after turning bypass on", f.HeadCommitID(t, f.g.ID), head)
	f.post("直通")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "outcome when bypassed", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "main frame when bypassed", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").called(records.CallBypassed, nil),
		ran,
		step("l1", "add_labels", "out"),
		step("r1", "record_sink", "out"),
	}})

	bp.Bypass(t, f, f.g.ID, "call1", false, ownerID)
	testutil.Eq(t, "head after turning bypass off", f.HeadCommitID(t, f.g.ID), head)
	f.post("不直通")
	tr = f.recordTrace(t, 2)
	testutil.Eq(t, "main frame after bypass is off", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").in(target).called(records.CallReturned, entered),
		ran,
		step("l1", "add_labels", "out"),
		step("r1", "record_sink", "out"),
	}})
}

type bypassRow struct {
	Node   string
	Callee int64
}

func (f *callFixture) bypassRows(t *testing.T) []bypassRow {
	t.Helper()
	var rs []store.BlueprintBypass
	if err := f.DB.Where("group_id = ?", f.g.ID).Order("node_id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	out := []bypassRow{}
	for _, r := range rs {
		out = append(out, bypassRow{Node: r.NodeID, Callee: r.CalleeBlueprintID})
	}
	return out
}

// E9 直通行记下的子蓝图和节点现在调用的不同（节点 ID 没变、改调另一张）：直通不生效，照常进新的那张。
// 对照：改调之前同一行让它直通。
func TestE9_BypassForAnotherCalleeDoesNotApply(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	ad := bp.Sub("ad", bp.Message).Name("广告检测").Chain(bp.AddLabels("in_ad"))
	other := bp.Sub("other", bp.Message).Name("另一张").Chain(bp.AddLabels("in_other"))
	c1 := f.commit(t, bp.Chain(bp.Message, bp.Call("ad"), bp.AddLabels("after"), bp.Record()), ad, other)

	bp.Bypass(t, f, f.g.ID, "call1", true, ownerID)
	f.post("直通")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "labels while calling the bypassed one", tr.Labels, []string{"after"})
	testutil.Eq(t, "main frame while calling the bypassed one", viewFrame(tr.Main), frameView{Blueprint: mainBP(c1, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").called(records.CallBypassed, nil),
		step("l1", "add_labels", "out"),
		step("r1", "record_sink", "out"),
	}})

	c2 := f.commit(t, bp.Chain(bp.Message, bp.Call("other"), bp.AddLabels("after"), bp.Record()))
	testutil.Eq(t, "bypass rows after calling another one", f.bypassRows(t), []bypassRow{{Node: "call1", Callee: c1.Blueprints["ad"]}})
	f.post("改调了")
	tr = f.recordTrace(t, 2)
	testutil.Eq(t, "labels after calling another one", tr.Labels, []string{"in_other", "after"})
	testutil.Eq(t, "main frame after calling another one", viewFrame(tr.Main), frameView{Blueprint: mainBP(c2, 2), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").called(records.CallReturned, &frameView{Blueprint: subBP(c2, "other", "另一张", 1),
			Steps: []stepView{startStep, step("l1", "add_labels", "out")}}),
		step("l1", "add_labels", "out"),
		step("r1", "record_sink", "out"),
	}})
}

// E10 必填输入引用 evt.reply_message、这次没回复：不进子蓝图，调用节点走 failed（end=failed、没有帧），
// 整次执行 ok；子蓝图里没有节点失败，所以不给它留临时执行日志。对照：回复了的消息照常进子蓝图、走 out。
func TestE10_RequiredInputReadingNilTakesFailed(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	ad := bp.Sub("ad", bp.Message, bp.PlainInput("target", bp.TypeMessage).Required()).Name("广告检测").
		Chain(bp.AddLabels("in_sub"))
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Call("ad").Input("i_target", "evt.reply_message").Failed(bp.AddLabels("caught"), bp.Record()),
		bp.AddLabels("after"), bp.Record(),
	), ad)

	f.post("没回复")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "outcome without a reply", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "labels without a reply", tr.Labels, []string{"caught"})
	testutil.Eq(t, "main frame without a reply", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "failed").
			in(map[string]records.StepInput{"i_target": {Ref: "evt.reply_message", Got: records.InputGot{Snapshot: "reply_message", Nil: true}}}).
			called(records.CallFailed, nil),
		step("l1", "add_labels", "out"),
		step("r1", "record_sink", "out"),
	}})
	f.Settle(t)
	testutil.Eq(t, "sub blueprint logs without a reply", f.logs(t, c.Blueprints["ad"]).Total, 0)
	testutil.Eq(t, "main blueprint logs without a reply", f.logs(t, c.Main).Total, 0)
	testutil.Eq(t, "failure counts without a reply", f.failedCounts(t), []failedCount{})

	f.postReply("回复了")
	tr = f.recordTrace(t, 2)
	testutil.Eq(t, "labels with a reply", tr.Labels, []string{"in_sub", "after"})
	testutil.Eq(t, "main frame with a reply", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").in(map[string]records.StepInput{"i_target": refIn("evt.reply_message", "reply_message")}).
			called(records.CallReturned, &frameView{Blueprint: subBP(c, "ad", "广告检测", 1),
				Inputs: map[string]records.InputGot{"target": {Snapshot: "reply_message"}},
				Steps:  []stepView{startStep, step("l1", "add_labels", "out")}}),
		step("l2", "add_labels", "out"),
		step("r2", "record_sink", "out"),
	}})
}

// E11 同一张子蓝图调用两次、填不同常量：两个帧，各读到自己的 input.kw（发出的文案和帧的普通输入都是
// 各自的值）。
func TestE11_TwoCallsOfOneSubBlueprintReadTheirOwnInputs(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	kw := bp.Sub("kw", bp.Message, bp.PlainInput("kw", bp.TypeText).Required()).Name("关键词").
		Chain(bp.SendMessage("kw={{ input.kw }}", 0))
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Call("kw").Const("i_kw", "价格"),
		bp.Call("kw").Const("i_kw", "地址"),
		bp.Record(),
	), kw)
	kwBP := subBP(c, "kw", "关键词", 1)
	frame := func(v string) *frameView {
		return &frameView{Blueprint: kwBP, Inputs: map[string]records.InputGot{"kw": {Value: v}},
			Steps: []stepView{startStep, step("a1", "send_message", "out")}}
	}

	f.post("两次")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "main frame", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").in(map[string]records.StepInput{"i_kw": constIn(`"价格"`, "价格")}).called(records.CallReturned, frame("价格")),
		step("call2", "call_blueprint", "out").in(map[string]records.StepInput{"i_kw": constIn(`"地址"`, "地址")}).called(records.CallReturned, frame("地址")),
		step("r1", "record_sink", "out"),
	}})
	f.Settle(t)
	testutil.Eq(t, "sent", f.sent(), []string{"kw=价格", "kw=地址"})
}

// US2 场景 9：可选输入调用节点没填：有默认值读到默认值，没有默认值读到空；对照：填了就读到填的。
func TestOptionalPlainInputsFallBackToDefaultOrNil(t *testing.T) {
	t.Parallel()
	f := startCall(t, nil)
	opt := bp.Sub("opt", bp.Message,
		bp.PlainInput("kw", bp.TypeText).Default("价格"),
		bp.PlainInput("note", bp.TypeText),
	).Name("可选").Chain(
		bp.SendMessage("kw={{ input.kw }}", 0),
		bp.Condition("input.note == nil").Else(bp.AddLabels("note_set")),
		bp.AddLabels("note_nil"),
	)
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Call("opt"),
		bp.Call("opt").Const("i_kw", "地址").Const("i_note", "有"),
		bp.Record(),
	), opt)
	optBP := subBP(c, "opt", "可选", 1)

	f.post("可选输入")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "labels", tr.Labels, []string{"note_nil", "note_set"})
	testutil.Eq(t, "main frame", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").called(records.CallReturned, &frameView{Blueprint: optBP,
			Inputs: map[string]records.InputGot{"kw": {Value: "价格"}, "note": {Nil: true}},
			Steps:  []stepView{startStep, step("a1", "send_message", "out"), step("c1", "condition", "yes"), step("l2", "add_labels", "out")}}),
		step("call2", "call_blueprint", "out").
			in(map[string]records.StepInput{"i_kw": constIn(`"地址"`, "地址"), "i_note": constIn(`"有"`, "有")}).
			called(records.CallReturned, &frameView{Blueprint: optBP,
				Inputs: map[string]records.InputGot{"kw": {Value: "地址"}, "note": {Value: "有"}},
				Steps:  []stepView{startStep, step("a1", "send_message", "out"), step("c1", "condition", "no"), step("l1", "add_labels", "out")}}),
		step("r1", "record_sink", "out"),
	}})
	f.Settle(t)
	testutil.Eq(t, "sent", f.sent(), []string{"kw=价格", "kw=地址"})
}

// E12 总时限在子蓝图里到了：整次执行 aborted，调用节点不走 failed（failed 分支的发送和记录都没发生），
// 主蓝图后面的也不执行。对照：同一张子蓝图里的决策按时回来时，主蓝图从 out 接着走。主蓝图开着调试模式，
// 两次执行都留临时执行日志，用来读执行链。
func TestE12_TaskTimeoutInSubBlueprintAbortsWithoutTakingFailed(t *testing.T) {
	t.Parallel()
	f := startCall(t, func(o *runner.Options) { o.TaskTimeout = time.Second })
	up, pre := f.PlatformUpstream(t, "plat", fakellm.ProtocolJev, f.llm.JevURL(), fakellm.Key, "jev-latest")
	ask := bp.Sub("ask", bp.Message).Name("问").Chain(bp.Decision(bp.Platform(up, pre), bp.YesNo("spam", "垃圾?")))
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Call("ask").Failed(bp.SendMessage("失败分支", 0), bp.Record()),
		bp.AddLabels("after"),
	), ask)
	f.debugMain(t, c.Main)
	askBP := subBP(c, "ask", "问", 1)
	material := map[string]records.StepInput{"material": refIn("evt.message", "message")}
	timeout := records.StepError{Category: runner.CategoryTimeout, Reason: runner.ReasonTaskTimeout}

	arrived := make(chan struct{}, 1)
	f.llm.Script(fakellm.Step{Delay: 30 * time.Second, Arrived: arrived})
	f.post("挂住")
	select {
	case <-arrived:
	case <-time.After(waitFor):
		t.Fatal("the decision request never reached fakellm")
	}
	logs := waitTraces(t, f.owner, f.g.ID, c.Main, 1)
	tr := f.log(t, c.Main, logs.Items[0].ID)
	testutil.Eq(t, "outcome when timed out", tr.Outcome, records.OutcomeAborted)
	testutil.Eq(t, "main frame when timed out", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "").failed(timeout).called(records.CallAborted, &frameView{Blueprint: askBP, Steps: []stepView{
			startStep, step("d1", "decision", "").in(material).failed(timeout),
		}}),
	}})
	f.Settle(t)
	testutil.Eq(t, "sent when timed out", f.sent(), []string{})
	testutil.Eq(t, "records when timed out", recordCount(t, f.AppEnv, f.g.ID), 0)
	testutil.Eq(t, "sub blueprint logs when timed out", f.logs(t, c.Blueprints["ask"]).Total, 0)

	f.post("按时")
	logs = waitTraces(t, f.owner, f.g.ID, c.Main, 2)
	tr = f.log(t, c.Main, logs.Items[0].ID)
	testutil.Eq(t, "outcome when answered", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "main frame when answered", viewFrame(tr.Main), frameView{Blueprint: mainBP(c, 1), Steps: []stepView{
		srcStep,
		step("call1", "call_blueprint", "out").called(records.CallReturned, &frameView{Blueprint: askBP, Steps: []stepView{
			startStep, step("d1", "decision", "out").in(material),
		}}),
		step("l1", "add_labels", "out"),
	}})
	f.Settle(t)
	testutil.Eq(t, "sent when answered", f.sent(), []string{})
}
