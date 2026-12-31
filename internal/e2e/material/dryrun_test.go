//go:build integration

package material

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// MAT-8: a dry run calls the LLM upstream for real and only plans the rest: no Telegram action, no
// record, temporary execution log, action log, group KV write or pool image; one usage row from dry_run.
func TestMAT8_DryRunHasNoSideEffects(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	g := bp.Chain(bp.Message,
		f.decision(),
		bp.Condition("d1.spam.prob >= 0.5"),
		bp.Delete().Ref("del"),
		bp.Ban().Ref("ban"),
		bp.DMAdmins(nodes.DMToAdmins, "看看").Ref("dm"),
		bp.KVWrite("incr", "warn:1").Ref("kvdb1"),
		bp.Record())
	before := f.sideEffects(t)
	if n := f.usage(t, "dry_run"); n != 0 {
		t.Fatalf("usage rows from dry_run before the dry run: %d", n)
	}

	r := f.dryRun(t, f.owner, g, formMessage("加我赚钱"), nil)
	r.MustStatus(t, http.StatusOK)
	tr := r.trace
	if tr.Trigger != records.TriggerDryRun || !strings.HasPrefix(tr.Task, "dry-") {
		t.Fatalf("trigger %q task %q, want dry_run and a dry- task", tr.Trigger, tr.Task)
	}
	if c := step(t, tr, "c1").Condition; c == nil || c.Result == nil || !*c.Result {
		t.Fatalf("condition %+v, want true", c)
	}
	for _, n := range []string{"del", "ban", "dm"} {
		st := step(t, tr, n)
		if st.Status != records.StatusOK || st.Action == nil || st.Action.Result != "dry_run" {
			t.Fatalf("%s: status %s action %+v, want ok dry_run", n, st.Status, st.Action)
		}
	}
	if dm := step(t, tr, "dm").Action; len(dm.Recipients) != 1 || dm.Recipients[0].ID != f.g.Owner || dm.Recipients[0].Result != "dry_run" {
		t.Fatalf("dm recipients %+v, want the owner with dry_run", dm.Recipients)
	}
	if k := step(t, tr, "kvdb1").KV; k == nil || !k.DryRun || k.Result == nil || !numberIs(k.Result.Value, 1) {
		t.Fatalf("kv step %+v, want a dry run incr to 1", k)
	}
	if rec := step(t, tr, "r1").Record; rec == nil || !rec.WouldRecord {
		t.Fatalf("record step %+v, want would_record", rec)
	}
	if tr.Outcome != records.OutcomeOK {
		t.Fatalf("outcome %s, want ended", tr.Outcome)
	}

	f.Settle(t)
	if after := f.sideEffects(t); !sameEffects(before, after) {
		t.Fatalf("side effects changed: before %+v, after %+v", before, after)
	}
	if n := f.usage(t, "dry_run"); n != 1 {
		t.Fatalf("usage rows from dry_run: %d, want 1", n)
	}
	if n := len(f.decisionBodies()); n != 1 {
		t.Fatalf("fakellm got %d decision requests, want 1", n)
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "kv", "entry")+"?name=warn:1").MustStatus(t, http.StatusNotFound)
}

func numberIs(v any, want float64) bool {
	switch n := v.(type) {
	case float64:
		return n == want
	case string:
		f, err := strconv.ParseFloat(n, 64)
		return err == nil && f == want
	}
	return false
}

func sameEffects(a, b sideEffects) bool {
	if a.records != b.records || a.actionLogs != b.actionLogs || a.kvKeys != b.kvKeys || a.kvItems != b.kvItems ||
		a.poolImages != b.poolImages || a.imageRefs != b.imageRefs || a.oversize != b.oversize || a.traces != b.traces {
		return false
	}
	for m, n := range a.calls {
		if b.calls[m] != n {
			return false
		}
	}
	return true
}

// MAT-9: who may dry-run, how often, and which samples are rejected; rejected requests do not count.
func TestMAT9_DryRunLimitsAndBadInput(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	bp.CommitMain(t, f, f.g.ID, f.owner.TelegramID, bp.Chain(bp.Message, bp.Record()))

	other := f.ServeGroup(t, testutil.GroupOptions{Owner: 11, Members: []int64{memberID}})
	bp.Commit(t, f, bp.Set{Group: other.ID, By: other.Owner, Main: bp.Chain(bp.Message, bp.Record())})
	f.TG.PushGroupText(other.ChatID, memberID, "别的群")
	otherRec := f.WaitRecords(t, other.ID, 1, waitFor)[0].ID

	g := bp.Chain(bp.Message, bp.Record())
	bad := bp.Chain(bp.Message, bp.Decision(bp.Platform(f.up+999, f.preset), bp.YesNo("spam", "x")), bp.Record())
	before := f.sideEffects(t)

	// A dry run runs the workspace's main blueprint, which takes every event: there is no longer a
	// sample of the wrong event (sample_event_mismatch).
	f.dryRun(t, f.Login(t, memberID), g, formMessage("x"), nil).MustStatus(t, http.StatusNotFound)
	f.dryRun(t, f.owner, g, recordSample(otherRec), nil).MustReason(t, http.StatusNotFound, "sample_not_found")
	f.dryRun(t, f.owner, g, formMessage(strings.Repeat("长", 4097)), nil).MustReason(t, http.StatusUnprocessableEntity, "sample_invalid")
	f.dryRun(t, f.owner, g, formMessage("x"), [][]byte{bytes.Repeat([]byte{1}, 4<<20+1)}).MustReason(t, http.StatusUnprocessableEntity, "sample_invalid")
	f.dryRun(t, f.owner, bad, formMessage("x"), nil).MustReason(t, http.StatusUnprocessableEntity, "graph_invalid")
	huge := append([]byte(`{"base":null,"blueprints":{},"deleted":[],"folders":{},"target":"main","sample":{"trace_id":"`), bytes.Repeat([]byte("a"), 24<<20)...)
	huge = append(huge, `"}}`...)
	f.owner.Post(t, testutil.GroupPath(f.g.ID, "blueprint-dry-run"), huge).MustStatus(t, http.StatusRequestEntityTooLarge)
	if n, err := f.Valkey.Exists(context.Background(), kv.DryRateKey(f.g.ID)).Result(); err != nil || n != 0 {
		t.Fatalf("rejected dry runs counted: key exists %d, %v", n, err)
	}

	f.dryRun(t, f.owner, g, formMessage(strings.Repeat("长", 4096)), nil).MustStatus(t, http.StatusOK)
	for i := 2; i <= 10; i++ {
		f.dryRun(t, f.owner, g, formMessage("x"), nil).MustStatus(t, http.StatusOK)
	}
	r := f.dryRun(t, f.owner, g, formMessage("x"), nil).MustReason(t, http.StatusTooManyRequests, "dry_run_rate_limited")
	if s, err := strconv.Atoi(r.Header.Get("Retry-After")); err != nil || s < 1 || s > 60 {
		t.Fatalf("Retry-After %q, want 1-60 seconds", r.Header.Get("Retry-After"))
	}

	f.Settle(t)
	if after := f.sideEffects(t); !sameEffects(before, after) {
		t.Fatalf("side effects changed: before %+v, after %+v", before, after)
	}
}

// MAT-9: with Valkey unreachable a dry run is refused instead of skipping the rate limit.
func TestMAT9_DryRunValkeyDown(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	if f.Miniredis == nil {
		t.Skip("needs miniredis to make Valkey fail")
	}
	f.Miniredis.SetError("ERR injected")
	r := f.dryRun(t, f.owner, bp.Chain(bp.Message, bp.Record()), formMessage("x"), nil)
	f.Miniredis.SetError("")
	r.MustReason(t, http.StatusServiceUnavailable, "dry_run_unavailable")
}

// dryBody is a dry run request with a target and plain inputs. contracts/execution.md §7 names the plain
// inputs but not their field; read here as inputs keyed by plain input ID in a call node's {ref} / {const} form.
type dryBody struct {
	bp.DryRunBody

	Inputs map[string]nodes.Input `json:"inputs,omitempty"`
}

func (f *fixture) postDry(t *testing.T, b dryBody) dryResp {
	t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	r := f.owner.Post(t, testutil.GroupPath(f.g.ID, "blueprint-dry-run"), raw)
	out := dryResp{Resp: r}
	if r.Status == http.StatusOK {
		var v struct {
			Trace records.Trace `json:"trace"`
		}
		r.JSON(t, &v)
		out.trace = v.Trace
	}
	return out
}

// dryOn dry-runs workspace w on target with sample and plain inputs.
func (f *fixture) dryOn(t *testing.T, w bp.Workspace, target string, sample map[string]any, inputs map[string]nodes.Input) dryResp {
	t.Helper()
	b := dryBody{DryRunBody: w.DryRun(sample), Inputs: inputs}
	b.Target = target
	return f.postDry(t, b)
}

func formReply(text, replyText string) map[string]any {
	s := formMessage(text)
	s["form"].(map[string]any)["reply"] = map[string]any{"text": replyText, "sender": map[string]any{"name": "Ann"}}
	return s
}

func formJoin() map[string]any {
	return map[string]any{"form": map[string]any{"event": "member_join", "member": map[string]any{"name": "新人"}, "method": "self"}}
}

// walkedPorts is every step of a trace in execution order as blueprint key/node/port.
func walkedPorts(tr records.Trace) []string {
	out := []string{}
	records.Walk(tr, func(b records.FrameBlueprint, s records.Step) {
		port := ""
		if s.Port != nil {
			port = *s.Port
		}
		out = append(out, b.Key+"/"+s.NodeID+"/"+port)
	})
	return out
}

func refInput(path string) nodes.Input { return nodes.Input{Ref: path} }

// adCheck is the 广告检测 sub blueprint: its message input target is an ad when it has a t.me/ link.
func adCheck() bp.Blueprint {
	return bp.Sub("ad", bp.Message, bp.PlainInput("target", bp.TypeMessage).Required()).Name("广告检测").Chain(
		bp.Condition(`input.target.text contains "t.me/"`).Else(bp.AddLabels("clean")),
		bp.AddLabels("ad"),
	)
}

// E25 子蓝图单独试跑，「目标」从样例选 evt.reply_message：只跑这张（从开始节点进，主蓝图不跑），跑的是工作区里
// 改过的图，帧的普通输入取到被回复的消息；执行链 workspace=true、commit 是工作区的基础。对照：同一张图「目标」
// 选 evt.message，取到触发的消息、走 no。
func TestE25_DryRunOfASubBlueprintAlone(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	old := bp.Sub("ad", bp.Message, bp.PlainInput("target", bp.TypeMessage).Required()).Name("广告检测").Chain(bp.AddLabels("old"))
	c := bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID,
		Main: bp.Chain(bp.Message, bp.Call("ad").Input("i_target", "evt.message"), bp.Record()), Subs: []bp.Blueprint{old}})
	w := bp.HeadBody(t, f, f.g.ID).WithSub(adCheck())
	sample := formReply("看看", "加群 t.me/spam_ch")

	r := f.dryOn(t, w, "ad", sample, map[string]nodes.Input{"i_target": refInput("evt.reply_message")})
	r.MustStatus(t, http.StatusOK)
	tr := r.trace
	testutil.Eq(t, "workspace", tr.Workspace, true)
	testutil.Eq(t, "dry run", tr.DryRun, true)
	testutil.Eq(t, "commit", *tr.Commit, c.Commit)
	testutil.Eq(t, "outcome", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "frame blueprint", tr.Main.Blueprint, records.FrameBlueprint{ID: c.Blueprints["ad"], Key: "ad", Name: "广告检测", Version: 0})
	testutil.Eq(t, "frame inputs", tr.Main.Inputs, map[string]records.InputGot{"target": {Snapshot: "reply_message"}})
	testutil.Eq(t, "walked", walkedPorts(tr), []string{"ad/start/out", "ad/c1/yes", "ad/l2/out"})
	testutil.Eq(t, "labels", tr.Labels, []string{"ad"})

	r = f.dryOn(t, w, "ad", sample, map[string]nodes.Input{"i_target": refInput("evt.message")})
	r.MustStatus(t, http.StatusOK)
	testutil.Eq(t, "frame inputs with evt.message", r.trace.Main.Inputs, map[string]records.InputGot{"target": {Snapshot: "message"}})
	testutil.Eq(t, "walked with evt.message", walkedPorts(r.trace), []string{"ad/start/out", "ad/c1/no", "ad/l1/out"})
}

// E26 主蓝图上调用了一张还没提交的子蓝图：试跑主蓝图能跑，调用步骤带子蓝图的帧（蓝图 ID 0、版本 0），里面的
// 步骤列得出来。
func TestE26_DryRunReachesAnUncommittedSubBlueprint(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	main := bp.Chain(bp.Message, bp.Call("ad").Input("i_target", "evt.message"), bp.Record())
	w := bp.HeadBody(t, f, f.g.ID).WithMain(main).WithSub(adCheck())

	r := f.dryOn(t, w, "main", formMessage("加群 t.me/spam_ch"), nil)
	r.MustStatus(t, http.StatusOK)
	testutil.Eq(t, "walked", walkedPorts(r.trace),
		[]string{"main/message/out", "main/call1/out", "ad/start/out", "ad/c1/yes", "ad/l2/out", "main/r1/out"})
	call := step(t, r.trace, "call1")
	if call.Call == nil || call.Call.Frame == nil {
		t.Fatalf("call step %+v has no frame", call)
	}
	testutil.Eq(t, "call end", call.Call.End, records.CallReturned)
	testutil.Eq(t, "sub frame blueprint", call.Call.Frame.Blueprint, records.FrameBlueprint{Key: "ad", Name: "广告检测"})
	testutil.Eq(t, "labels", r.trace.Labels, []string{"ad"})
}

// E27 样例的事件种类和子蓝图的开始节点不同：拒绝，原因 sample_invalid。对照：入群事件的样例照常跑。
func TestE27_DryRunOfASubBlueprintRejectsASampleOfAnotherEvent(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	welcome := bp.Sub("welcome", bp.MemberJoin).Name("欢迎").Chain(bp.AddLabels("hi"))
	w := bp.HeadBody(t, f, f.g.ID).WithSub(welcome)

	f.dryOn(t, w, "welcome", formMessage("你好"), nil).MustReason(t, http.StatusUnprocessableEntity, "sample_invalid")

	r := f.dryOn(t, w, "welcome", formJoin(), nil)
	r.MustStatus(t, http.StatusOK)
	testutil.Eq(t, "walked with a member join sample", walkedPorts(r.trace), []string{"welcome/start/out", "welcome/l1/out"})
}

// 主蓝图试跑：直通照实际状态（开着时调用步骤 end=bypassed、不进子蓝图、走 out；关掉后进子蓝图），主蓝图停用时
// 照常跑。
func TestDryRunOfTheMainBlueprintFollowsBypassAndIgnoresDisabled(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	c := bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID,
		Main: bp.Chain(bp.Message, bp.Call("ad").Input("i_target", "evt.message"), bp.Record()), Subs: []bp.Blueprint{adCheck()}})
	run := func() records.Trace {
		t.Helper()
		r := f.dryOn(t, bp.HeadBody(t, f, f.g.ID), "main", formMessage("你好"), nil)
		r.MustStatus(t, http.StatusOK)
		return r.trace
	}
	through := []string{"main/message/out", "main/call1/out", "ad/start/out", "ad/c1/no", "ad/l1/out", "main/r1/out"}

	testutil.Eq(t, "walked with bypass off", walkedPorts(run()), through)

	bp.Bypass(t, f, f.g.ID, "call1", true, f.owner.TelegramID)
	tr := run()
	testutil.Eq(t, "walked with bypass on", walkedPorts(tr), []string{"main/message/out", "main/call1/out", "main/r1/out"})
	call := step(t, tr, "call1")
	if call.Call == nil {
		t.Fatalf("call step %+v has no call", call)
	}
	testutil.Eq(t, "call end with bypass on", call.Call.End, records.CallBypassed)
	testutil.Eq(t, "call frame with bypass on", call.Call.Frame == nil, true)
	testutil.Eq(t, "commit with bypass on", *tr.Commit, c.Commit)

	bp.Bypass(t, f, f.g.ID, "call1", false, f.owner.TelegramID)
	f.owner.Put(t, testutil.GroupPath(f.g.ID, "main-blueprint", "disabled"), map[string]any{"disabled": true}).MustStatus(t, http.StatusOK)
	tr = run()
	testutil.Eq(t, "outcome with the main blueprint disabled", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "walked with the main blueprint disabled", walkedPorts(tr), through)
}

// 试跑只检查要跑到的蓝图：主蓝图试跑检查它和它调用的子蓝图，调用的子蓝图有结构错误 → 422 graph_invalid，
// 没被调用的子蓝图有错不挡；子蓝图单独试跑只检查自己，它有错 → 422，主蓝图有错不挡。
func TestDryRunRejectsStructuralErrorsOnlyInTheBlueprintsItRuns(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	broken := bp.Sub("bad", bp.Message).Name("坏的").Chain(bp.Condition(`evt.message.nosuch == 1`))
	brokenMain := bp.Chain(bp.Message, bp.Condition(`evt.message.nosuch == 1`), bp.Record())
	callsAd := bp.Chain(bp.Message, bp.Call("ad").Input("i_target", "evt.message"), bp.Record())
	callsBad := bp.Chain(bp.Message, bp.Call("bad"), bp.Record())
	head := bp.HeadBody(t, f, f.g.ID)
	target := map[string]nodes.Input{"i_target": refInput("evt.message")}

	f.dryOn(t, head.WithMain(callsBad).WithSub(broken), "main", formMessage("x"), nil).MustReason(t, http.StatusUnprocessableEntity, "graph_invalid")
	f.dryOn(t, head.WithMain(callsAd).WithSub(adCheck()).WithSub(broken), "main", formMessage("x"), nil).MustStatus(t, http.StatusOK)
	f.dryOn(t, head.WithMain(brokenMain).WithSub(broken), "bad", formMessage("x"), nil).MustReason(t, http.StatusUnprocessableEntity, "graph_invalid")
	f.dryOn(t, head.WithMain(brokenMain).WithSub(adCheck()), "ad", formMessage("x"), target).MustStatus(t, http.StatusOK)
}

type fieldErr struct {
	Location string `json:"location"`
	Message  string `json:"message"`
}

func fieldErrs(t *testing.T, r dryResp) []fieldErr {
	t.Helper()
	var e struct {
		Errors []fieldErr `json:"errors"`
	}
	r.MustReason(t, http.StatusUnprocessableEntity, "invalid_input").JSON(t, &e)
	return e.Errors
}

// execution.md §7：试跑的 target 和普通输入在限频之前检查，拒绝是 422 invalid_input、指向出错的字段，不占限频次数：
// 各种拒绝各两次（12 次，多于每分钟 10 次）之后限频键还不存在，合法的仍能跑满 10 次，第 11 次才 429。
func TestDryRunRejectsABadTargetOrBadInputsWithoutTakingTheRateLimit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	chk := bp.Sub("chk", bp.Message, bp.PlainInput("target", bp.TypeMessage).Required(), bp.PlainInput("kw", bp.TypeText)).
		Name("检查").Chain(bp.AddLabels("seen"))
	w := bp.HeadBody(t, f, f.g.ID).WithMain(bp.Chain(bp.Message, bp.Call("chk").Input("i_target", "evt.message"), bp.Record())).WithSub(chk)
	target := refInput("evt.message")
	cases := []struct {
		name   string
		target string
		inputs map[string]nodes.Input
		want   []fieldErr
	}{
		{"target not in the workspace", "knope01", nil, []fieldErr{{"body.target", "unknown_value"}}},
		{"main blueprint with inputs", "main", map[string]nodes.Input{"i_target": target}, []fieldErr{{"body.inputs", "not_applicable"}}},
		{"required input missing", "chk", map[string]nodes.Input{}, []fieldErr{{"body.inputs/i_target", "input_required"}}},
		{"unknown input ID", "chk", map[string]nodes.Input{"i_target": target, "i_nope": {Const: json.RawMessage(`"x"`)}},
			[]fieldErr{{"body.inputs/i_nope", "input_unknown"}}},
		{"constant for a message input", "chk", map[string]nodes.Input{"i_target": {Const: json.RawMessage(`"x"`)}},
			[]fieldErr{{"body.inputs/i_target", "not_applicable"}}},
		{"reference to a missing property", "chk", map[string]nodes.Input{"i_target": refInput("evt.x")},
			[]fieldErr{{"body.inputs/i_target", "ref_unknown"}}},
	}
	for range 2 {
		for _, c := range cases {
			testutil.Eq(t, c.name, fieldErrs(t, f.dryOn(t, w, c.target, formMessage("x"), c.inputs)), c.want)
		}
	}
	if n, err := f.Valkey.Exists(context.Background(), kv.DryRateKey(f.g.ID)).Result(); err != nil || n != 0 {
		t.Fatalf("rejected dry runs counted: key exists %d, %v", n, err)
	}

	for i := 1; i <= 10; i++ {
		r := f.dryOn(t, w, "chk", formMessage("x"), map[string]nodes.Input{"i_target": target, "i_kw": {Const: json.RawMessage(`"价格"`)}})
		r.MustStatus(t, http.StatusOK)
		testutil.Eq(t, "outcome of valid run "+strconv.Itoa(i), r.trace.Outcome, records.OutcomeOK)
	}
	f.dryOn(t, w, "chk", formMessage("x"), map[string]nodes.Input{"i_target": target}).
		MustReason(t, http.StatusTooManyRequests, "dry_run_rate_limited")
}

// 子蓝图单独试跑，必填的「目标」选 evt.reply_message、样例没有被回复的消息：照常 200，outcome failed，trace.error 是
// nil_input（原因是输入 ID，和正式执行的 nil_input 同一口径），子蓝图里一步都没走；对照：样例带回复 → ok、走完。
func TestDryRunOfASubBlueprintFailsWhenARequiredInputReadsNil(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	w := bp.HeadBody(t, f, f.g.ID).WithSub(adCheck())
	reply := map[string]nodes.Input{"i_target": refInput("evt.reply_message")}

	r := f.dryOn(t, w, "ad", formMessage("看看"), reply)
	r.MustStatus(t, http.StatusOK)
	testutil.Eq(t, "outcome without a reply", r.trace.Outcome, records.OutcomeFailed)
	testutil.Eq(t, "error without a reply", r.trace.Error, &records.StepError{Category: "nil_input", Reason: "i_target"})
	testutil.Eq(t, "walked without a reply", walkedPorts(r.trace), []string{})

	r = f.dryOn(t, w, "ad", formReply("看看", "加群 t.me/spam_ch"), reply)
	r.MustStatus(t, http.StatusOK)
	testutil.Eq(t, "outcome with a reply", r.trace.Outcome, records.OutcomeOK)
	testutil.Eq(t, "error with a reply", r.trace.Error, (*records.StepError)(nil))
	testutil.Eq(t, "walked with a reply", walkedPorts(r.trace), []string{"ad/start/out", "ad/c1/yes", "ad/l2/out"})
}

// 裁定：主蓝图试跑调用一张没改过的已提交子蓝图，帧里是它的行 ID 和已提交的版本（这里提交过两次 → 2）；对照：
// 工作区里改了它 → 同一行 ID、版本 0。
func TestDryRunOfTheMainBlueprintNamesAnUnchangedSubBlueprintByItsCommittedVersion(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	main := bp.Chain(bp.Message, bp.Call("ad").Input("i_target", "evt.message"), bp.Record())
	v1 := bp.Sub("ad", bp.Message, bp.PlainInput("target", bp.TypeMessage).Required()).Name("广告检测").Chain(bp.AddLabels("v1"))
	bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID, Main: main, Subs: []bp.Blueprint{v1}})
	c := bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID, Subs: []bp.Blueprint{adCheck()}})
	adID := c.Blueprints["ad"]
	changedMain := bp.Chain(bp.Message, bp.AddLabels("pre"), bp.Call("ad").Input("i_target", "evt.message"), bp.Record())
	frameOf := func(w bp.Workspace) records.FrameBlueprint {
		t.Helper()
		r := f.dryOn(t, w, "main", formMessage("你好"), nil)
		r.MustStatus(t, http.StatusOK)
		call := step(t, r.trace, "call1")
		if call.Call == nil || call.Call.Frame == nil {
			t.Fatalf("call step %+v has no frame", call)
		}
		return call.Call.Frame.Blueprint
	}

	testutil.Eq(t, "frame of the unchanged sub blueprint", frameOf(bp.HeadBody(t, f, f.g.ID).WithMain(changedMain)),
		records.FrameBlueprint{ID: adID, Key: "ad", Name: "广告检测", Version: 2})
	changedAd := bp.Sub("ad", bp.Message, bp.PlainInput("target", bp.TypeMessage).Required()).Name("广告检测").Chain(bp.AddLabels("v3"))
	testutil.Eq(t, "frame of the changed sub blueprint", frameOf(bp.HeadBody(t, f, f.g.ID).WithMain(changedMain).WithSub(changedAd)),
		records.FrameBlueprint{ID: adID, Key: "ad", Name: "广告检测", Version: 0})
}
