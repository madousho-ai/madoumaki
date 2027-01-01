//go:build integration

package runner_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-telegram/bot/models"
	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

// startMacro serves a group with owner 10, admin 11 and member 500, the senders a quick condition tells apart.
func startMacro(t *testing.T) *callFixture {
	t.Helper()
	f := &callFixture{llm: fakellm.New(t)}
	f.AppEnv = testutil.StartApp(t, testutil.AppOptions{LLM: f.llm})
	f.g = f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Admins: []int64{adminID}, Members: []int64{memberID}})
	f.owner = f.Login(t, ownerID)
	return f
}

func (f *callFixture) postAs(from *models.User, text string) int {
	id := newMsgID()
	f.TG.PushGroupMessage(f.g.ChatID, models.Message{ID: id, From: from, Text: text})
	return id
}

// postAnonymous posts text as an anonymous group admin: Telegram sends it from GroupAnonymousBot on behalf
// of the group itself.
func (f *callFixture) postAnonymous(text string) int {
	id := newMsgID()
	fg, _ := f.TG.Group(f.g.ChatID)
	f.TG.PushGroupMessage(f.g.ChatID, models.Message{ID: id, Text: text,
		From:       &models.User{ID: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"},
		SenderChat: &models.Chat{ID: f.g.ChatID, Type: models.ChatTypeSupergroup, Title: fg.Title}})
	return id
}

var (
	memberUser = &models.User{ID: memberID, FirstName: "Mem"}
	adminUser  = &models.User{ID: adminID, FirstName: "Adm"}
)

// macroStep is a step with what a quick condition or switch writes into it.
type macroStep struct {
	Node, Kind, Status, Port string
	Error                    *records.StepError
	Result                   string
	Unmet                    []string
	Branch                   string
	Evals                    []records.SwitchEval
}

func macroSteps(fr records.Frame) []macroStep {
	out := []macroStep{}
	for _, s := range fr.Steps {
		v := macroStep{Node: s.NodeID, Kind: s.Kind, Status: s.Status, Error: s.Error, Result: s.Result, Unmet: s.Unmet, Branch: s.Branch, Evals: s.Evals}
		if s.Port != nil {
			v.Port = *s.Port
		}
		out = append(out, v)
	}
	return out
}

func okStep(node, kind, port string) macroStep {
	return macroStep{Node: node, Kind: kind, Status: records.StatusOK, Port: port}
}

func quickStep(node, result string, unmet ...string) macroStep {
	s := okStep(node, "quick_condition", result)
	s.Result = result
	if len(unmet) > 0 {
		s.Unmet = unmet
	}
	return s
}

func switchStep(node, branch string, evals ...records.SwitchEval) macroStep {
	s := okStep(node, "switch", branch)
	s.Branch, s.Evals = branch, evals
	return s
}

func eval(branch string, value bool, reads ...records.Read) records.SwitchEval {
	return records.SwitchEval{Branch: branch, Value: &value, Reads: reads}
}

func textRead(text string) records.Read { return records.Read{Path: "evt.message.text", Value: text} }

var srcMacro = okStep("message", "event_source", "out")

// E21 匿名群管理员发消息、快捷条件默认全勾：算作群管理员，走 no，unmet 只有 not_admin（evt.sender 是空，
// 所以 not_bot 照样满足，虽然 Telegram 的发送者是 GroupAnonymousBot）；no 那条线上 evt.sender 读到空。
// 对照：普通成员走 yes，unmet 不出现。
func TestE21_AnonymousAdminIsAnAdmin(t *testing.T) {
	t.Parallel()
	f := startMacro(t)
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Quick().Else(bp.Condition("evt.sender == nil").Else(bp.AddLabels("has_sender")), bp.AddLabels("no_sender"), bp.Record()),
		bp.AddLabels("passed"), bp.Record(),
	))

	f.postAnonymous("匿名管理员发言")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "outcome for the anonymous admin", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "labels for the anonymous admin", tr.Labels, []string{"no_sender"})
	testutil.Eq(t, "steps for the anonymous admin", macroSteps(tr.Main), []macroStep{
		srcMacro,
		quickStep("q1", "no", "not_admin"),
		okStep("c1", "condition", "yes"),
		okStep("l2", "add_labels", "out"),
		okStep("r1", "record_sink", "out"),
	})
	cond := tr.Main.Steps[2].Condition
	testutil.Eq(t, "evt.sender read by the anonymous admin's condition", cond.Reads, []records.Read{{Path: "evt.sender", Nil: true, NilAt: "evt.sender"}})
	testutil.Eq(t, "main blueprint version", tr.Main.Blueprint, mainBP(c, 1))

	f.postAs(memberUser, "成员发言")
	tr = f.recordTrace(t, 2)
	testutil.Eq(t, "labels for a member", tr.Labels, []string{"passed"})
	testutil.Eq(t, "steps for a member", macroSteps(tr.Main), []macroStep{
		srcMacro,
		quickStep("q1", "yes"),
		okStep("l3", "add_labels", "out"),
		okStep("r2", "record_sink", "out"),
	})
}

var errAdminList = errors.New("macro_test: admin list unavailable")

// failAdminList makes the runner's read of the group's admin list fail while the returned flag is set.
// Only that read is hit (it is the one selecting users.language_code), so logins and the API keep working.
// It must be called before the group sees traffic: gorm does not guard registering callbacks against
// queries running at the same time.
func failAdminList(t *testing.T, db *gorm.DB) *atomic.Bool {
	t.Helper()
	on := &atomic.Bool{}
	fail := func(tx *gorm.DB) {
		if on.Load() && tx.Statement.Table == "group_admins" && strings.Contains(strings.Join(tx.Statement.Selects, ","), "users.language_code") {
			_ = tx.AddError(errAdminList)
		}
	}
	if err := db.Callback().Row().Before("gorm:row").Register("macro_test:fail_admin_list_row", fail); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Query().Before("gorm:query").Register("macro_test:fail_admin_list_query", fail); err != nil {
		t.Fatal(err)
	}
	return on
}

// E22 查群管理名单失败、not_admin 勾着：快捷条件这一步失败（不当作「不是管理员」走 yes），整次执行失败，
// 主蓝图留一份临时执行日志、失败节点 q1，不写执行记录。对照：名单读得到时同一个成员走 yes。
func TestE22_AdminListFailureFailsTheQuickCondition(t *testing.T) {
	t.Parallel()
	f := startMacro(t)
	broken := failAdminList(t, f.DB)
	c := f.commit(t, bp.Chain(bp.Message, bp.Quick(nodes.QuickNotAdmin).Else(bp.AddLabels("no"), bp.Record()), bp.AddLabels("yes"), bp.Record()))

	broken.Store(true)
	f.postAs(memberUser, "名单读不到")
	logs := waitTraces(t, f.owner, f.g.ID, c.Main, 1)
	broken.Store(false)
	task := logs.Items[0].Task
	testutil.Eq(t, "main blueprint log", viewLog(logs.Items[0]),
		logView{ID: task, Task: task, Outcome: records.OutcomeFailed, KeptFor: records.KeptForFailed, FailedNode: "q1", FailedBlueprint: "main"})
	tr := f.log(t, c.Main, task)
	testutil.Eq(t, "outcome when the admin list fails", tr.Outcome, records.OutcomeFailed)
	// The contract names no error category for this; an unexpected storage error is internal everywhere else.
	failed := macroStep{Node: "q1", Kind: "quick_condition", Status: records.StatusFailed,
		Error: &records.StepError{Category: runner.CategoryInternal, Reason: runner.ReasonInternal}}
	steps := macroSteps(tr.Main)
	if len(steps) != 2 {
		t.Fatalf("steps when the admin list fails %+v, want the source and q1", steps)
	}
	// A failed step took no output, so it has no result either; checked last so the rest still runs.
	failedResult := steps[1].Result
	steps[1].Result = ""
	testutil.Eq(t, "steps when the admin list fails", steps, []macroStep{srcMacro, failed})
	f.Settle(t)
	testutil.Eq(t, "records when the admin list fails", recordCount(t, f.AppEnv, f.g.ID), 0)

	f.postAs(memberUser, "名单读得到")
	tr = f.recordTrace(t, 1)
	testutil.Eq(t, "labels when the admin list is read", tr.Labels, []string{"yes"})
	testutil.Eq(t, "steps when the admin list is read", macroSteps(tr.Main), []macroStep{
		srcMacro, quickStep("q1", "yes"), okStep("l2", "add_labels", "out"), okStep("r2", "record_sink", "out"),
	})
	testutil.Eq(t, "result of the failed quick condition", failedResult, "")
}

// switchGraph is a switch with three branches, recorded before it so every message leaves a record.
func switchGraph() bp.Node {
	return bp.Switch(
		bp.Branch("b1", "/help", `evt.message.text == "/help"`, bp.AddLabels("help").Ref("lh")),
		bp.Branch("b2", "/report", `evt.message.text startsWith "/report"`, bp.AddLabels("report").Ref("lr")),
		bp.Branch("b3", "", `evt.message.text == "/report x"`, bp.AddLabels("never").Ref("ln")),
	)
}

// E23 分流节点第二条命中：执行链里一步，evals 两项（b1 false、b2 true，各带读到的值），走 b2；第三条虽然也为
// true 但不再求值。对照：第一条命中只有一项 eval；都不命中走 else、三项 eval 都是 false。
func TestE23_SwitchTakesTheFirstTrueBranch(t *testing.T) {
	t.Parallel()
	f := startMacro(t)
	f.commit(t, bp.Chain(bp.Message, bp.Record().Ref("r1"), switchGraph(), bp.AddLabels("other").Ref("le")))

	cases := []struct {
		text   string
		labels []string
		sw     macroStep
		after  macroStep
	}{
		{"/report x", []string{"report"},
			switchStep("sw1", "b2", eval("b1", false, textRead("/report x")), eval("b2", true, textRead("/report x"))),
			okStep("lr", "add_labels", "out")},
		{"/help", []string{"help"},
			switchStep("sw1", "b1", eval("b1", true, textRead("/help"))),
			okStep("lh", "add_labels", "out")},
		{"你好", []string{"other"},
			switchStep("sw1", "else", eval("b1", false, textRead("你好")), eval("b2", false, textRead("你好")), eval("b3", false, textRead("你好"))),
			okStep("le", "add_labels", "out")},
	}
	for i, c := range cases {
		f.postAs(memberUser, c.text)
		tr := f.recordTrace(t, i+1)
		testutil.Eq(t, c.text+": outcome", tr.Outcome, records.OutcomeOK)
		testutil.Eq(t, c.text+": labels", tr.Labels, c.labels)
		testutil.Eq(t, c.text+": steps", macroSteps(tr.Main), []macroStep{srcMacro, okStep("r1", "record_sink", "out"), c.sw, c.after})
	}
}

// E24 分流节点第一条表达式运行时出错（正则由消息文字给出、不合法）：节点失败、不走任何输出，evals 只有出错的
// 那一项，后面的分支不再求值；整次执行失败，主蓝图一份临时执行日志、失败节点 sw1。对照：正则合法时照常走 b1。
func TestE24_SwitchExpressionErrorFailsTheNode(t *testing.T) {
	t.Parallel()
	f := startMacro(t)
	c := f.commit(t, bp.Chain(bp.Message,
		bp.Switch(
			bp.Branch("b1", "匹配", `"x" matches evt.message.text`, bp.AddLabels("matched").Ref("lm"), bp.Record().Ref("rm")),
			bp.Branch("b2", "", `true`, bp.AddLabels("second").Ref("ls"), bp.Record().Ref("rs")),
		),
		bp.AddLabels("other").Ref("le"), bp.Record().Ref("re"),
	))

	f.postAs(memberUser, "(")
	logs := waitTraces(t, f.owner, f.g.ID, c.Main, 1)
	task := logs.Items[0].Task
	testutil.Eq(t, "main blueprint log", viewLog(logs.Items[0]),
		logView{ID: task, Task: task, Outcome: records.OutcomeFailed, KeptFor: records.KeptForFailed, FailedNode: "sw1", FailedBlueprint: "main"})
	tr := f.log(t, c.Main, task)
	testutil.Eq(t, "outcome when the expression fails", tr.Outcome, records.OutcomeFailed)
	steps := macroSteps(tr.Main)
	if len(steps) != 2 || len(steps[1].Evals) != 1 || steps[1].Evals[0].Error == nil {
		t.Fatalf("steps when the expression fails %+v, want the source and a failed switch with one erroring eval", steps)
	}
	// Where the expression library places a runtime error inside the expression is its own business; the
	// code and the regexp message are what the step must carry.
	iss := steps[1].Evals[0].Error
	testutil.Eq(t, "eval error", [2]string{iss.Code, iss.Detail}, [2]string{"expr_regex", "error parsing regexp: missing closing ): `(`"})
	steps[1].Evals[0].Error = nil
	testutil.Eq(t, "steps when the expression fails", steps, []macroStep{
		srcMacro,
		{Node: "sw1", Kind: "switch", Status: records.StatusFailed,
			Error: &records.StepError{Category: runner.CategoryExpression, Reason: "expr_regex"},
			Evals: []records.SwitchEval{{Branch: "b1", Reads: []records.Read{textRead("(")}}}},
	})
	f.Settle(t)
	testutil.Eq(t, "records when the expression fails", recordCount(t, f.AppEnv, f.g.ID), 0)

	f.postAs(memberUser, "x")
	tr = f.recordTrace(t, 1)
	testutil.Eq(t, "labels when the expression holds", tr.Labels, []string{"matched"})
	testutil.Eq(t, "steps when the expression holds", macroSteps(tr.Main), []macroStep{
		srcMacro, switchStep("sw1", "b1", eval("b1", true, textRead("x"))), okStep("lm", "add_labels", "out"), okStep("rm", "record_sink", "out"),
	})
}

type checkIssue struct {
	Location string `json:"location"`
	Code     string `json:"code"`
}

type checkResp struct {
	Blueprints map[string]struct {
		Errors   []checkIssue `json:"errors"`
		Warnings []checkIssue `json:"warnings"`
	} `json:"blueprints"`
}

// US3 场景 2：默认全勾的快捷条件、no 不接：检查没有任何问题；群管理员发消息走 no，执行链写明 unmet，整次执行
// ok、到此为止（不写执行记录、没有失败日志）。对照：普通成员走 yes、写执行记录。
func TestUS3_S2_AdminTakesNoAndNoMayStayUnwired(t *testing.T) {
	t.Parallel()
	f := startMacro(t)
	g := bp.Chain(bp.Message, bp.Quick(), bp.AddLabels("passed"), bp.Record())
	c := f.commit(t, g)
	var cfg map[string]bool
	if err := json.Unmarshal(nodeConfig(t, f, c.Commit, "q1"), &cfg); err != nil {
		t.Fatal(err)
	}
	testutil.Eq(t, "committed quick condition", cfg, map[string]bool{"not_admin": true, "not_bot": true, "not_auto_forward": true, "not_edited": true})
	f.debugMain(t, c.Main)

	f.postAs(adminUser, "管理员发言")
	logs := waitTraces(t, f.owner, f.g.ID, c.Main, 1)
	testutil.Eq(t, "admin's log", viewLog(logs.Items[0]),
		logView{ID: logs.Items[0].Task, Task: logs.Items[0].Task, Outcome: records.OutcomeOK, KeptFor: records.KeptForDebug})
	tr := f.log(t, c.Main, logs.Items[0].ID)
	testutil.Eq(t, "admin's steps", macroSteps(tr.Main), []macroStep{srcMacro, quickStep("q1", "no", "not_admin")})
	f.Settle(t)
	testutil.Eq(t, "records after the admin", recordCount(t, f.AppEnv, f.g.ID), 0)
	testutil.Eq(t, "failure counts after the admin", len(f.failedCounts(t)), 0)

	f.postAs(memberUser, "成员发言")
	tr = f.recordTrace(t, 1)
	testutil.Eq(t, "member's steps", macroSteps(tr.Main), []macroStep{
		srcMacro, quickStep("q1", "yes"), okStep("l1", "add_labels", "out"), okStep("r1", "record_sink", "out"),
	})

	// The check as the editor calls it, over HTTP: an unwired no is no problem at all.
	chk := testutil.Do[checkResp](t, f.owner, http.MethodPost, testutil.GroupPath(f.g.ID, "blueprint-check"),
		bp.HeadBody(t, f, f.g.ID).WithMain(g), http.StatusOK)
	main, ok := chk.Blueprints["main"]
	if !ok {
		t.Fatalf("check has no main blueprint: %+v", chk)
	}
	testutil.Eq(t, "check errors", len(main.Errors), 0)
	testutil.Eq(t, "check warnings", len(main.Warnings), 0)
}

// nodeConfig is the stored config of node id in commit's main blueprint, as the commit API returns it.
func nodeConfig(t *testing.T, f *callFixture, commit int64, id string) json.RawMessage {
	t.Helper()
	var got struct {
		Blueprints []struct {
			Key   string `json:"key"`
			Graph struct {
				Nodes []struct {
					ID     string          `json:"id"`
					Config json.RawMessage `json:"config"`
				} `json:"nodes"`
			} `json:"graph"`
		} `json:"blueprints"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "blueprint-commits", strconv.FormatInt(commit, 10))).MustStatus(t, http.StatusOK).JSON(t, &got)
	var out []json.RawMessage
	for _, b := range got.Blueprints {
		for _, n := range b.Graph.Nodes {
			if b.Key == "main" && n.ID == id {
				out = append(out, n.Config)
			}
		}
	}
	if len(out) != 1 {
		t.Fatalf("commit %d has %d main blueprint nodes %s, want 1", commit, len(out), id)
	}
	return out[0]
}

// US3 场景 6：分支名字。执行链的步骤按契约只写分支 ID（branch、evals[].branch），名字从执行记录指着的
// 提交里的图取：起了名的是「/help」，没起名的名字是空、界面显示条件本身。
func TestUS3_S6_BranchNamesComeWithTheCommit(t *testing.T) {
	t.Parallel()
	f := startMacro(t)
	c := f.commit(t, bp.Chain(bp.Message, bp.Record().Ref("r1"), bp.Switch(
		bp.Branch("b1", "/help", `evt.message.text == "/help"`),
		bp.Branch("b2", "", `evt.message.text == "/start"`),
	)))

	f.postAs(memberUser, "/start")
	tr := f.recordTrace(t, 1)
	testutil.Eq(t, "trace commit", *tr.Commit, c.Commit)
	testutil.Eq(t, "steps", macroSteps(tr.Main), []macroStep{
		srcMacro, okStep("r1", "record_sink", "out"),
		switchStep("sw1", "b2", eval("b1", false, textRead("/start")), eval("b2", true, textRead("/start"))),
	})
	type branch struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Expr string `json:"expr"`
	}
	var cfg struct {
		Branches []branch `json:"branches"`
	}
	if err := json.Unmarshal(nodeConfig(t, f, *tr.Commit, "sw1"), &cfg); err != nil {
		t.Fatal(err)
	}
	testutil.Eq(t, "branches of the executed commit", cfg.Branches, []branch{
		{"b1", "/help", `evt.message.text == "/help"`},
		{"b2", "", `evt.message.text == "/start"`},
	})
}
