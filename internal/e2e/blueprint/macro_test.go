//go:build integration

package blueprint_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// portsWalked is every step of a trace in execution order as blueprint key/node/port, the port a step
// left by ("" when it took none).
func portsWalked(tr records.Trace) []string {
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

// macroOf is what the quick condition or switch step nodeID of the main frame wrote.
type macroOf struct {
	Result string
	Unmet  []string
	Branch string
	Evals  []records.SwitchEval
}

func mainMacro(t *testing.T, tr records.Trace, nodeID string) macroOf {
	t.Helper()
	for _, s := range tr.Main.Steps {
		if s.NodeID == nodeID {
			return macroOf{Result: s.Result, Unmet: s.Unmet, Branch: s.Branch, Evals: s.Evals}
		}
	}
	t.Fatalf("no step for %s in %v", nodeID, portsWalked(tr))
	return macroOf{}
}

func evalOf(branch string, value bool, text string) records.SwitchEval {
	return records.SwitchEval{Branch: branch, Value: &value, Reads: []records.Read{{Path: "evt.message.text", Value: text}}}
}

// commitConfigs maps node ID to stored config for every node of commit's main blueprint.
func (f *fixture) commitConfigs(t *testing.T, commit int64) map[string]json.RawMessage {
	t.Helper()
	var gr struct {
		Nodes []struct {
			ID     string          `json:"id"`
			Config json.RawMessage `json:"config"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(f.commitGraph(t, commit), &gr); err != nil {
		t.Fatal(err)
	}
	out := map[string]json.RawMessage{}
	for _, n := range gr.Nodes {
		out[n.ID] = n.Config
	}
	return out
}

// US3 Independent Test：消息事件线上 记录 → 快捷条件（默认全勾）→ 分流（/help、/report，否则调用「广告检测」），
// 快捷条件的「否」接一个标签。四种发送者（普通成员、群管理员、bot、匿名群管理员）和三种消息（/help、/report x、
// 普通消息）逐一核对快捷条件的走向、分流节点的分支和执行链里的一步；再加频道身份、频道自动转发、编辑过的消息
// 各一条，把另外两个勾选项和「频道身份不算管理员」也走一遍。
func TestUS3_IndependentTest(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	ad := bp.Sub("ad", bp.Message, bp.PlainInput("target", bp.TypeMessage).Required()).Name("广告检测").Chain(
		bp.Condition(`input.target.text contains "t.me/"`).Else(bp.AddLabels("clean").Ref("lclean")),
		bp.AddLabels("ad").Ref("lad"),
	)
	main := bp.Chain(bp.Message,
		bp.Record().Ref("r1"),
		bp.Quick().Ref("q1").Else(bp.AddLabels("skipped").Ref("lskip")),
		bp.Switch(
			bp.Branch("b1", "/help", `evt.message.text == "/help"`, bp.SendMessage("帮助", 0).Ref("ahelp")),
			bp.Branch("b2", "/report", `evt.message.text startsWith "/report"`, bp.AddLabels("report").Ref("lrep")),
		).Ref("sw1"),
		bp.Call("ad").Ref("call1").Input("i_target", "evt.message"),
	)
	c := bp.Commit(t, f, bp.Set{Group: f.Group.ID, By: ownerID, Main: main, Subs: []bp.Blueprint{ad}})
	var q1 map[string]bool
	if err := json.Unmarshal(f.commitConfigs(t, c.Commit)["q1"], &q1); err != nil {
		t.Fatal(err)
	}
	testutil.Eq(t, "committed quick condition", q1, map[string]bool{"not_admin": true, "not_bot": true, "not_auto_forward": true, "not_edited": true})

	fg, _ := f.TG.Group(f.Group.ChatID)
	group := models.Chat{ID: f.Group.ChatID, Type: models.ChatTypeSupergroup, Title: fg.Title}
	channel := models.Chat{ID: -1009000000031, Type: models.ChatTypeChannel, Title: "本群频道", Username: "own_ch"}
	member := user(memberID, "Dee")

	skipped := func(unmet ...string) macroOf { return macroOf{Result: "no", Unmet: unmet} }
	skippedWalk := []string{"main/message/out", "main/r1/out", "main/q1/no", "main/lskip/out"}
	normal := []string{"main/message/out", "main/r1/out", "main/q1/yes", "main/sw1/else", "main/call1/out", "ad/start/out", "ad/c1/no", "ad/lclean/out"}
	elseOf := func(text string) macroOf {
		return macroOf{Branch: "else", Evals: []records.SwitchEval{evalOf("b1", false, text), evalOf("b2", false, text)}}
	}
	cases := []struct {
		name   string
		send   func()
		quick  macroOf
		sw     *macroOf
		labels []string
		walked []string
	}{
		{"member, plain message", func() { f.say(member, "你好") }, macroOf{Result: "yes"}, new(elseOf("你好")), []string{"clean"}, normal},
		{"member, /help", func() { f.say(member, "/help") }, macroOf{Result: "yes"},
			&macroOf{Branch: "b1", Evals: []records.SwitchEval{evalOf("b1", true, "/help")}}, []string{},
			[]string{"main/message/out", "main/r1/out", "main/q1/yes", "main/sw1/b1", "main/ahelp/out"}},
		{"member, /report x", func() { f.say(member, "/report x") }, macroOf{Result: "yes"},
			&macroOf{Branch: "b2", Evals: []records.SwitchEval{evalOf("b1", false, "/report x"), evalOf("b2", true, "/report x")}}, []string{"report"},
			[]string{"main/message/out", "main/r1/out", "main/q1/yes", "main/sw1/b2", "main/lrep/out"}},
		{"member, ad", func() { f.say(member, "看 t.me/spam_ch") }, macroOf{Result: "yes"}, new(elseOf("看 t.me/spam_ch")), []string{"ad"},
			[]string{"main/message/out", "main/r1/out", "main/q1/yes", "main/sw1/else", "main/call1/out", "ad/start/out", "ad/c1/yes", "ad/lad/out"}},
		{"admin", func() { f.say(user(adminID, "Adm"), "/help") }, skipped("not_admin"), nil, []string{"skipped"}, skippedWalk},
		{"bot", func() { f.say(&models.User{ID: 5001, IsBot: true, FirstName: "Spam", Username: "spam_bot"}, "/help") },
			skipped("not_bot"), nil, []string{"skipped"}, skippedWalk},
		{"anonymous admin", func() {
			f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: nextMsgID(), Text: "/help", SenderChat: &group,
				From: &models.User{ID: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"}})
		}, skipped("not_admin"), nil, []string{"skipped"}, skippedWalk},
		{"channel identity", func() {
			f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: nextMsgID(), Text: "你好", SenderChat: &channel,
				From: &models.User{ID: 136817688, IsBot: true, FirstName: "Channel", Username: "Channel_Bot"}})
		}, macroOf{Result: "yes"}, new(elseOf("你好")), []string{"clean"}, normal},
		{"automatic forward", func() { f.TG.PushAutomaticForward(f.Group.ChatID, channel, "频道新帖") },
			skipped("not_auto_forward"), nil, []string{"skipped"}, skippedWalk},
		{"edited", func() {
			f.TG.PushGroupEdit(f.Group.ChatID, models.Message{ID: nextMsgID(), From: member, Text: "改过"}, int(time.Now().Unix()))
		}, skipped("not_edited"), nil, []string{"skipped"}, skippedWalk},
	}
	for i, cs := range cases {
		cs.send()
		tr := f.waitRecord(t, i+1).Trace
		testutil.Eq(t, cs.name+": outcome", tr.Outcome, records.OutcomeOK)
		testutil.Eq(t, cs.name+": quick condition", mainMacro(t, tr, "q1"), cs.quick)
		if cs.sw != nil {
			testutil.Eq(t, cs.name+": switch", mainMacro(t, tr, "sw1"), *cs.sw)
		}
		testutil.Eq(t, cs.name+": labels", tr.Labels, cs.labels)
		testutil.Eq(t, cs.name+": walked", portsWalked(tr), cs.walked)
	}
	f.Settle(t)
	var sent []string
	for _, call := range f.TG.Calls("sendMessage", f.Group.ChatID) {
		sent = append(sent, call.Params["text"])
	}
	testutil.Eq(t, "sent", sent, []string{"帮助"})
}

// 入群事件线上的快捷条件只有 not_bot、not_added_by_admin，新放的两项都勾；入群申请线上没有勾选项，存成 {}，
// 永远走 yes。执行时：自己入群的普通成员 yes；bot 入群 no、unmet [not_bot]；群管理员拉进来的 no、
// unmet [not_added_by_admin]；普通成员拉进来的 yes。
func TestUS3_QuickConditionOnJoinLines(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	c := bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Main(
		bp.On(bp.MemberJoin, bp.Record().Ref("rj"), bp.Quick().Ref("qj").Else(bp.AddLabels("join_no").Ref("ljn")), bp.AddLabels("join_yes").Ref("ljy")),
		bp.On(bp.JoinRequest, bp.Record().Ref("rr"), bp.Quick().Ref("qr").Else(bp.AddLabels("req_no").Ref("lrn")), bp.AddLabels("req_yes").Ref("lry")),
	))
	cfg := f.commitConfigs(t, c.Commit)
	testutil.Eq(t, "committed member join quick condition", string(cfg["qj"]), `{"not_added_by_admin":true,"not_bot":true}`)
	testutil.Eq(t, "committed join request quick condition", string(cfg["qr"]), `{}`)

	f.TG.SetUserKind(f.Group.ChatID, 61, true, false)
	joinYes := []string{"main/member_join/out", "main/rj/out", "main/qj/yes", "main/ljy/out"}
	joinNo := []string{"main/member_join/out", "main/rj/out", "main/qj/no", "main/ljn/out"}
	cases := []struct {
		name   string
		send   func()
		quick  macroOf
		labels []string
		walked []string
	}{
		{"member joins", func() { f.TG.JoinMember(f.Group.ChatID, 60, faketg.JoinOptions{}) }, macroOf{Result: "yes"}, []string{"join_yes"}, joinYes},
		{"bot joins", func() { f.TG.JoinMember(f.Group.ChatID, 61, faketg.JoinOptions{}) }, macroOf{Result: "no", Unmet: []string{"not_bot"}}, []string{"join_no"}, joinNo},
		{"admin adds", func() { f.TG.JoinMember(f.Group.ChatID, 62, faketg.JoinOptions{By: adminID}) },
			macroOf{Result: "no", Unmet: []string{"not_added_by_admin"}}, []string{"join_no"}, joinNo},
		{"member adds", func() { f.TG.JoinMember(f.Group.ChatID, 63, faketg.JoinOptions{By: memberID}) }, macroOf{Result: "yes"}, []string{"join_yes"}, joinYes},
		{"join request", func() { f.TG.PushJoinRequest(f.Group.ChatID, models.User{ID: 70, FirstName: "Req"}, "", nil, 0) },
			macroOf{Result: "yes"}, []string{"req_yes"}, []string{"main/join_request/out", "main/rr/out", "main/qr/yes", "main/lry/out"}},
	}
	for i, cs := range cases {
		cs.send()
		tr := f.waitRecord(t, i+1).Trace
		node := "qj"
		if tr.Event == nodes.EventJoinRequest {
			node = "qr"
		}
		testutil.Eq(t, cs.name+": outcome", tr.Outcome, records.OutcomeOK)
		testutil.Eq(t, cs.name+": quick condition", mainMacro(t, tr, node), cs.quick)
		testutil.Eq(t, cs.name+": labels", tr.Labels, cs.labels)
		testutil.Eq(t, cs.name+": walked", portsWalked(tr), cs.walked)
	}
}

// 勾选项按事件检查（graph.md §2 的表）：入群事件线上勾 not_admin、入群申请线上勾 not_bot 都是
// not_applicable，定位到那一项；对照：两条线上用各自事件的全部项（入群申请是空）没有错误。走编辑器用的
// HTTP 检查接口。
func TestUS3_QuickItemsCheckedAgainstTheEvent(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	check := func(g blueprint.Graph) []problem {
		t.Helper()
		chk := testutil.Do[eventCheck](t, f.Owner, http.MethodPost, f.path("blueprint-check"), bp.Body(nil).WithMain(g), http.StatusOK)
		main, ok := chk.Blueprints["main"]
		if !ok {
			t.Fatalf("check has no main blueprint: %+v", chk)
		}
		return main.Errors
	}
	join := func(q bp.Node) blueprint.Graph { return bp.Main(bp.On(bp.MemberJoin, q.Ref("qj"), bp.Record())) }
	request := func(q bp.Node) blueprint.Graph { return bp.Main(bp.On(bp.JoinRequest, q.Ref("qr"), bp.Record())) }

	testutil.Eq(t, "not_admin on a member join line", check(join(bp.Quick(nodes.QuickNotAdmin))),
		[]problem{{Location: "nodes/qj/config/not_admin", Code: "not_applicable"}})
	testutil.Eq(t, "not_bot on a join request line", check(request(bp.Quick(nodes.QuickNotBot))),
		[]problem{{Location: "nodes/qr/config/not_bot", Code: "not_applicable"}})
	testutil.Eq(t, "every member join box", len(check(join(bp.Quick()))), 0)
	testutil.Eq(t, "a join request quick condition", len(check(request(bp.Quick()))), 0)
}

// stepIn is what the quick condition or switch step nodeID of blueprint key wrote, in any frame.
func stepIn(t *testing.T, tr records.Trace, key, nodeID string) macroOf {
	t.Helper()
	var out *macroOf
	records.Walk(tr, func(b records.FrameBlueprint, s records.Step) {
		if b.Key == key && s.NodeID == nodeID {
			out = &macroOf{Result: s.Result, Unmet: s.Unmet, Branch: s.Branch, Evals: s.Evals}
		}
	})
	if out == nil {
		t.Fatalf("no step for %s/%s in %v", key, nodeID, portsWalked(tr))
	}
	return *out
}

// 宏节点 placement 是 both：子蓝图里放快捷条件和分流，和主蓝图里的分流一起经 HTTP 提交（configSchema 登记了两种
// 宏节点才收得下），检查没有问题；执行时主蓝图分流命中后调用子蓝图，子蓝图里快捷条件、分流照常走。对照：
// 群管理员在子蓝图里走快捷条件的 no；主蓝图分流都不命中走 else、不进子蓝图。
func TestUS3_MacroNodesInASubBlueprintCommittedOverHTTP(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	k1 := bp.Sub("k1", bp.Message).Chain(
		bp.Quick().Ref("qs").Else(bp.AddLabels("sub_no").Ref("lno")),
		bp.Switch(bp.Branch("help", "帮助", `evt.message.text == "/help"`, bp.AddLabels("sub_help").Ref("lhelp"))).Ref("sws"),
		bp.AddLabels("sub_else").Ref("lelse"),
	)
	main := bp.Chain(bp.Message,
		bp.Record().Ref("r1"),
		bp.Switch(bp.Branch("cmd", "", `evt.message.text startsWith "/"`, bp.Call("k1").Ref("callk"))).Ref("swm"),
		bp.AddLabels("main_else").Ref("lmain"),
	)
	c := f.accepted(t, bp.Body(nil).WithSub(k1).WithMain(main), map[string]blueprintIssues{"main": none, "k1": none})
	testutil.Eq(t, "committed main switch", string(f.commitConfigs(t, c)["swm"]),
		`{"branches":[{"expr":"evt.message.text startsWith \"/\"","id":"cmd","name":""}]}`)

	member, admin := user(memberID, "Dee"), user(adminID, "Adm")
	into := []string{"main/message/out", "main/r1/out", "main/swm/cmd", "main/callk/out", "k1/start/out"}
	cases := []struct {
		name   string
		from   *models.User
		text   string
		quick  *macroOf
		sw     *macroOf
		labels []string
		walked []string
	}{
		{"member, /help", member, "/help", &macroOf{Result: "yes"},
			&macroOf{Branch: "help", Evals: []records.SwitchEval{evalOf("help", true, "/help")}}, []string{"sub_help"},
			append(into, "k1/qs/yes", "k1/sws/help", "k1/lhelp/out")},
		{"member, /x", member, "/x", &macroOf{Result: "yes"},
			&macroOf{Branch: "else", Evals: []records.SwitchEval{evalOf("help", false, "/x")}}, []string{"sub_else"},
			append(into, "k1/qs/yes", "k1/sws/else", "k1/lelse/out")},
		{"admin, /help", admin, "/help", &macroOf{Result: "no", Unmet: []string{"not_admin"}}, nil, []string{"sub_no"},
			append(into, "k1/qs/no", "k1/lno/out")},
		{"member, plain message", member, "你好", nil, nil, []string{"main_else"},
			[]string{"main/message/out", "main/r1/out", "main/swm/else", "main/lmain/out"}},
	}
	for i, cs := range cases {
		f.say(cs.from, cs.text)
		tr := f.waitRecord(t, i+1).Trace
		testutil.Eq(t, cs.name+": outcome", tr.Outcome, records.OutcomeOK)
		testutil.Eq(t, cs.name+": walked", portsWalked(tr), cs.walked)
		testutil.Eq(t, cs.name+": labels", tr.Labels, cs.labels)
		if cs.quick != nil {
			testutil.Eq(t, cs.name+": sub quick condition", stepIn(t, tr, "k1", "qs"), *cs.quick)
		}
		if cs.sw != nil {
			testutil.Eq(t, cs.name+": sub switch", stepIn(t, tr, "k1", "sws"), *cs.sw)
		}
	}
}

// 编辑器选项（GET blueprint-options）：每种事件的快捷条件勾选项按表的顺序给出键、等价表达式（research R7）和
// 新放时是否勾上（FR-038 全勾），入群申请没有；limits.switch_branches 是 20（FR-037）。
func TestUS3_EditorOptionsListQuickItemsAndTheSwitchBranchLimit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	type item struct {
		Key     string `json:"key"`
		Expr    string `json:"expr"`
		Default bool   `json:"default"`
	}
	var opts struct {
		Events []struct {
			Event      string `json:"event"`
			QuickItems []item `json:"quick_items"`
		} `json:"events"`
		Limits struct {
			SwitchBranches int `json:"switch_branches"`
		} `json:"limits"`
	}
	f.Owner.Get(t, f.path("blueprint-options")).MustStatus(t, http.StatusOK).JSON(t, &opts)
	got := map[string][]item{}
	for _, e := range opts.Events {
		got[e.Event] = e.QuickItems
	}
	testutil.Eq(t, "quick items", got, map[string][]item{
		"message": {
			{"not_admin", "evt.sender != nil && !evt.sender.is_admin", true},
			{"not_bot", "evt.sender == nil || !evt.sender.is_bot", true},
			{"not_auto_forward", "!evt.message.is_automatic_forward", true},
			{"not_edited", "!evt.message.is_edited", true},
		},
		"member_join": {
			{"not_bot", "!evt.member.is_bot", true},
			{"not_added_by_admin", "!evt.member_join.added_by_admin", true},
		},
		"join_request": {},
	})
	testutil.Eq(t, "switch branches", opts.Limits.SwitchBranches, 20)
}
