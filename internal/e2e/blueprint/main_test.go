//go:build integration

package blueprint_test

import (
	"bufio"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// startDebugLog is start with the log at debug, where intake logs each event it drops and why.
func startDebugLog(t *testing.T, tune func(*setup)) *fixture {
	t.Helper()
	return start(t, func(s *setup) {
		s.opts.Configure = func(c *config.Config) { c.Log.Level = "debug" }
		if tune != nil {
			tune(s)
		}
	})
}

// intakeDrop is one "intake dropped event" log line: intake has no other outlet for why it
// dropped an event.
type intakeDrop struct {
	EventID int64
	Reason  string
}

// drops lists the events intake dropped for the fixture's group, in log order.
func (f *fixture) drops(t *testing.T) []intakeDrop {
	t.Helper()
	out := []intakeDrop{}
	sc := bufio.NewScanner(strings.NewReader(f.log.String()))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		var l struct {
			Msg     string `json:"msg"`
			GroupID int64  `json:"group_id"`
			EventID int64  `json:"event_id"`
			Reason  string `json:"reason"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.Msg != "intake dropped event" || l.GroupID != f.Group.ID {
			continue
		}
		out = append(out, intakeDrop{EventID: l.EventID, Reason: l.Reason})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

type mainListItem struct {
	ID      int64  `json:"id"`
	Key     string `json:"key"`
	IsMain  bool   `json:"is_main"`
	Name    string `json:"name"`
	Version int    `json:"version"`
}

type mainList struct {
	Head *struct {
		ID int64 `json:"id"`
	} `json:"head"`
	Blueprints []mainListItem `json:"blueprints"`
}

func (f *fixture) mainList(t *testing.T) mainList {
	t.Helper()
	return testutil.Do[mainList](t, f.Owner, http.MethodGet, f.path("blueprints"), nil, http.StatusOK)
}

type eventIssues struct {
	Errors     []problem         `json:"errors"`
	NodeEvents map[string]string `json:"node_events"`
}

type eventCheck struct {
	Blueprints map[string]eventIssues `json:"blueprints"`
}

type eventCommit struct {
	Commit *struct {
		ID      int64    `json:"id"`
		Changed []string `json:"changed"`
	} `json:"commit"`
	Issues map[string]eventIssues `json:"issues"`
}

func (f *fixture) postCommit(t *testing.T, body bp.CommitBody) *testutil.Resp {
	t.Helper()
	return f.Owner.Post(t, f.path("blueprint-commits"), body)
}

// sourceIDs lists the IDs of the event sources in one commit's main blueprint, sorted.
func (f *fixture) sourceIDs(t *testing.T, commitID int64) []string {
	t.Helper()
	var g blueprint.Graph
	if err := json.Unmarshal(f.commitGraph(t, commitID), &g); err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, n := range g.Nodes {
		if n.Kind == "event_source" {
			out = append(out, n.ID)
		}
	}
	slices.Sort(out)
	return out
}

// without drops the node with id from a graph bp built: bp always lays out all three event sources.
func without(g blueprint.Graph, id string) blueprint.Graph {
	g.Nodes = slices.DeleteFunc(slices.Clone(g.Nodes), func(n blueprint.GraphNode) bool { return n.ID == id && n.Kind == "event_source" })
	return g
}

var threeSources = map[string]string{"message": "message", "member_join": "member_join", "join_request": "join_request"}

// US1 场景 1：新群恰好一张主蓝图、三个消息源；主蓝图删不掉；提交时漏掉的消息源补回来，
// 消息源的位置被别的节点占了是结构错误。
func TestUS1_S1_NewGroupHasOneMainBlueprint(t *testing.T) {
	t.Parallel()
	t.Run("新群", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		l := f.mainList(t)
		testutil.Eq(t, "head", l.Head, nil)
		testutil.Eq(t, "blueprints", l.Blueprints, []mainListItem{{ID: 0, Key: "main", IsMain: true, Name: "主蓝图", Version: 0}})
		chk := testutil.Do[eventCheck](t, f.Owner, http.MethodPost, f.path("blueprint-check"), bp.Body(nil), http.StatusOK)
		testutil.Eq(t, "checked blueprints", slices.Sorted(maps.Keys(chk.Blueprints)), []string{"main"})
		testutil.Eq(t, "node events", chk.Blueprints["main"].NodeEvents, threeSources)
		testutil.Eq(t, "errors", chk.Blueprints["main"].Errors, []problem{})
	})
	t.Run("主蓝图删不掉", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		c := bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.Record()))
		before := f.CommitState(t, f.Group.ID)
		w := bp.HeadBody(t, f, f.Group.ID)
		w.Deleted = []string{"main"}
		var r eventCommit
		f.postCommit(t, w.WithMessage("删主蓝图")).MustStatus(t, http.StatusOK).JSON(t, &r)
		testutil.Eq(t, "commit", r.Commit, nil)
		testutil.Eq(t, "commit state", f.CommitState(t, f.Group.ID), before)
		testutil.Eq(t, "blueprints", f.mainList(t).Blueprints, []mainListItem{{ID: c.Main, Key: "main", IsMain: true, Name: "主蓝图", Version: 1}})
	})
	t.Run("漏掉的消息源补回来", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		g := without(bp.Chain(bp.Message, bp.Record()), "member_join")
		var r eventCommit
		f.postCommit(t, bp.Body(nil).WithMain(g).WithMessage("少一个消息源")).MustStatus(t, http.StatusCreated).JSON(t, &r)
		testutil.Eq(t, "errors", r.Issues["main"].Errors, []problem{})
		testutil.Eq(t, "event sources in the commit", f.sourceIDs(t, r.Commit.ID), []string{"join_request", "member_join", "message"})
	})
	t.Run("消息源的位置被别的节点占了", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		before := f.CommitState(t, f.Group.ID)
		g := without(bp.Main(bp.On(bp.Message, bp.Record()), bp.Loose(bp.AddLabels("x").Ref("member_join"))), "member_join")
		var r graphInvalid
		f.postCommit(t, bp.Body(nil).WithMain(g).WithMessage("占位")).MustReason(t, http.StatusUnprocessableEntity, blueprint.ReasonGraphInvalid).JSON(t, &r)
		testutil.Eq(t, "errors", r.Issues["main"].Errors, []problem{{Location: "nodes/member_join", Code: "entry_missing"}})
		testutil.Eq(t, "commit state", f.CommitState(t, f.Group.ID), before)
		testutil.Eq(t, "head", f.mainList(t).Head, nil)
	})
}

// US1 场景 2：消息事件线接了、入群事件线没接：消息按图执行；入群事件被 intake 以 not_wired 丢弃，
// 开着调试模式也不留执行链。
func TestUS1_S2_UnwiredMemberJoinIsDropped(t *testing.T) {
	t.Parallel()
	f := startDebugLog(t, nil)
	bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.Record().Ref("r1")))
	testutil.Eq(t, "wired events", f.CommitRows(t, f.Group.ID)[0].Wired, `["message"]`)
	mainID := f.debug(t)

	f.say(user(memberID, "Dee"), "一条消息")
	d := f.waitRecord(t, 1)
	testutil.Eq(t, "record event", d.Event, "message")
	testutil.Eq(t, "record steps", stepKinds(d.Trace), []string{"event_source", "record_sink"})

	f.TG.JoinMember(f.Group.ChatID, 50, faketg.JoinOptions{})
	f.Settle(t)

	testutil.Eq(t, "records", f.recordCount(t), 1)
	p := f.traces(t, mainID)
	testutil.Eq(t, "trace total", p.Total, 1)
	testutil.Eq(t, "trace event", p.Items[0].Event, "message")
	joins := testutil.Do[tracePage](t, f.Owner, http.MethodGet, bpPath(f, mainID, "traces")+"?event=member_join", nil, http.StatusOK)
	testutil.Eq(t, "member_join traces", joins.Total, 0)
	testutil.Eq(t, "staged tasks", f.taskKeys(t), []string{})
	testutil.Eq(t, "intake drops", f.drops(t), []intakeDrop{{EventID: 50, Reason: "not_wired"}})
}

// US1 场景 8：蓝图引用名用了保留根名，检查报 ref_reserved，提交 422 且什么都没写。
func TestUS1_S8_ReservedRefRejected(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"evt", "input", "run"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := start(t, nil)
			bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.Record()))
			before := f.CommitState(t, f.Group.ID)
			g := bp.Chain(bp.Message, f.money().Ref(name), bp.Record())
			want := []problem{{Location: "nodes/" + name + "/ref", Code: "ref_reserved"}}

			w := bp.HeadBody(t, f, f.Group.ID).WithMain(g)
			chk := testutil.Do[eventCheck](t, f.Owner, http.MethodPost, f.path("blueprint-check"), w, http.StatusOK)
			testutil.Eq(t, "check errors", chk.Blueprints["main"].Errors, want)

			var r graphInvalid
			f.postCommit(t, w.WithMessage("保留名")).MustReason(t, http.StatusUnprocessableEntity, blueprint.ReasonGraphInvalid).JSON(t, &r)
			testutil.Eq(t, "commit errors", r.Issues["main"].Errors, want)
			testutil.Eq(t, "commit state", f.CommitState(t, f.Group.ID), before)
		})
	}
}

// US1 场景 9：主蓝图上没有快捷条件，管理员、群主、bot、匿名管理员发的消息都照常进主蓝图。
func TestUS1_S9_AdminAndBotMessagesRun(t *testing.T) {
	t.Parallel()
	f := startDebugLog(t, nil)
	bp.CommitMain(t, f, f.Group.ID, ownerID, bp.Chain(bp.Message, bp.Record()))
	fg, _ := f.TG.Group(f.Group.ChatID)

	f.say(user(adminID, "Adm"), "管理员发言")
	f.say(user(ownerID, "Own"), "群主发言")
	f.say(&models.User{ID: 5001, IsBot: true, FirstName: "Spam", Username: "spam_bot"}, "bot 发言")
	f.TG.PushGroupMessage(f.Group.ChatID, models.Message{ID: nextMsgID(), Text: "匿名管理员发言",
		From:       &models.User{ID: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"},
		SenderChat: &models.Chat{ID: f.Group.ChatID, Type: models.ChatTypeSupergroup, Title: fg.Title}})
	f.WaitRecords(t, f.Group.ID, 4, waitFor)
	f.Settle(t)

	page := f.records(t)
	var excerpts []string
	for _, it := range page.Items {
		excerpts = append(excerpts, it.Summary.Excerpt)
	}
	slices.Sort(excerpts)
	testutil.Eq(t, "record total", page.Total, 4)
	testutil.Eq(t, "record excerpts", excerpts, []string{"bot 发言", "匿名管理员发言", "管理员发言", "群主发言"})
	testutil.Eq(t, "intake drops", f.drops(t), []intakeDrop{})
}

type deleteLog struct {
	Source        string  `json:"source"`
	BlueprintID   *int64  `json:"blueprint_id"`
	BlueprintName *string `json:"blueprint_name"`
	Version       *int    `json:"version"`
	NodeID        *string `json:"node_id"`
	Action        string  `json:"action"`
	MessageID     *int64  `json:"message_id"`
	Result        string  `json:"result"`
	RecordID      *int64  `json:"record_id"`
}

// US1 Independent Test：新群打开蓝图页 → 主蓝图一张、删不掉、三个消息源；消息事件线上接
// `evt.message.text matches "t\\.me/"` 和删除消息，提交；发命中的消息被删、执行链只有这一份；
// 再来入群事件，没接的入群事件线不处理。
func TestUS1_IndependentTest_DeleteTMeLinks(t *testing.T) {
	t.Parallel()
	f := startDebugLog(t, nil)
	gid := f.Group.ID

	// 打开蓝图页。
	l := f.mainList(t)
	testutil.Eq(t, "head on first open", l.Head, nil)
	testutil.Eq(t, "blueprints on first open", l.Blueprints, []mainListItem{{ID: 0, Key: "main", IsMain: true, Name: "主蓝图", Version: 0}})
	chk := testutil.Do[eventCheck](t, f.Owner, http.MethodPost, f.path("blueprint-check"), bp.Body(nil), http.StatusOK)
	testutil.Eq(t, "event sources on first open", chk.Blueprints["main"].NodeEvents, threeSources)

	// 接条件节点和删除消息，提交。
	g := bp.Chain(bp.Message, bp.Condition(`evt.message.text matches "t\\.me/"`).Ref("c1"), bp.Delete().Ref("del"))
	var cr eventCommit
	f.postCommit(t, bp.Body(nil).WithMain(g).WithMessage("删 t.me 链接")).MustStatus(t, http.StatusCreated).JSON(t, &cr)
	testutil.Eq(t, "changed", cr.Commit.Changed, []string{"main"})
	testutil.Eq(t, "commit errors", cr.Issues["main"].Errors, []problem{})
	rows := f.CommitRows(t, gid)
	testutil.Eq(t, "commit count", len(rows), 1)
	testutil.Eq(t, "commit id", rows[0].ID, cr.Commit.ID)
	testutil.Eq(t, "wired events", rows[0].Wired, `["message"]`)
	mainID := bp.MainID(t, f, gid)
	testutil.Eq(t, "blueprints after the commit", f.mainList(t).Blueprints, []mainListItem{{ID: mainID, Key: "main", IsMain: true, Name: "主蓝图", Version: 1}})

	// 主蓝图删不掉。
	before := f.CommitState(t, gid)
	w := bp.HeadBody(t, f, gid)
	w.Deleted = []string{"main"}
	var dr eventCommit
	f.postCommit(t, w.WithMessage("删主蓝图")).MustStatus(t, http.StatusOK).JSON(t, &dr)
	testutil.Eq(t, "commit of deleting main", dr.Commit, nil)
	testutil.Eq(t, "commit state after deleting main", f.CommitState(t, gid), before)

	f.debug(t)

	// 发一条命中的消息。
	hit := f.say(user(memberID, "Dee"), "加群看 t.me/spam_channel")
	f.TG.WaitFor("deleteMessage", 1, waitFor)
	f.Settle(t)
	dels := f.TG.Calls("deleteMessage")
	testutil.Eq(t, "deleteMessage calls", len(dels), 1)
	testutil.Eq(t, "deleted message", dels[0].Params["message_id"], itoa(hit))
	testutil.Eq(t, "deleted in chat", dels[0].Params["chat_id"], itoa64(f.Group.ChatID))

	p := f.traces(t, mainID)
	testutil.Eq(t, "traces after the hit", p.Total, 1)
	tr := f.trace(t, mainID, p.Items[0].ID).Trace
	testutil.Eq(t, "trace outcome", tr.Outcome, records.OutcomeOK)
	testutil.Eq(t, "trace commit", deref(tr.Commit), any(cr.Commit.ID))
	testutil.Eq(t, "trace blueprint key", tr.Main.Blueprint.Key, "main")
	testutil.Eq(t, "step kinds", stepKinds(tr), []string{"event_source", "condition", "delete_message"})
	testutil.Eq(t, "condition port", port(tr.Main.Steps[1]), any("yes"))
	testutil.Eq(t, "records", f.recordCount(t), 0)

	var logs struct {
		Items []deleteLog `json:"items"`
		Total int         `json:"total"`
	}
	f.Owner.Get(t, f.path("action-logs")).MustStatus(t, http.StatusOK).JSON(t, &logs)
	testutil.Eq(t, "action log total", logs.Total, 1)
	testutil.Eq(t, "action log", logs.Items[0], deleteLog{
		Source: "blueprint", BlueprintID: &mainID, BlueprintName: new("主蓝图"), Version: new(1), NodeID: new("del"),
		Action: "delete_message", MessageID: new(int64(hit)), Result: "ok",
	})

	// 不命中的消息不删。
	f.say(user(memberID, "Dee"), "你好")
	f.waitTraces(t, mainID, 2)
	f.Settle(t)
	testutil.Eq(t, "deleteMessage calls after a miss", len(f.TG.Calls("deleteMessage")), 1)

	// 入群事件：入群事件线没接，不处理。
	f.TG.JoinMember(f.Group.ChatID, 50, faketg.JoinOptions{})
	f.Settle(t)
	testutil.Eq(t, "traces after the join", f.traces(t, mainID).Total, 2)
	joins := testutil.Do[tracePage](t, f.Owner, http.MethodGet, bpPath(f, mainID, "traces")+"?event=member_join", nil, http.StatusOK)
	testutil.Eq(t, "member_join traces", joins.Total, 0)
	testutil.Eq(t, "intake drops", f.drops(t), []intakeDrop{{EventID: 50, Reason: "not_wired"}})
	testutil.Eq(t, "actions after the join", len(f.TG.Calls("deleteMessage")), 1)
}
