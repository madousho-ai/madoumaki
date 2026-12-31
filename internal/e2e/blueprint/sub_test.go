//go:build integration

package blueprint_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// none is a checked blueprint without problems.
var none = blueprintIssues{Errors: []problem{}, Warnings: []problem{}}

// rejected checks w and commits it over HTTP: the check answers want, the commit is refused with
// 422 graph_invalid and the same issues, and nothing is written.
func (f *fixture) rejected(t *testing.T, w bp.Workspace, want map[string]blueprintIssues) {
	t.Helper()
	before := f.CommitState(t, f.Group.ID)
	chk := testutil.Do[checkResult](t, f.Owner, http.MethodPost, f.path("blueprint-check"), w, http.StatusOK)
	testutil.Eq(t, "check issues", chk.Blueprints, want)
	var r graphInvalid
	f.postCommit(t, w.WithMessage("应被拒")).MustReason(t, http.StatusUnprocessableEntity, blueprint.ReasonGraphInvalid).JSON(t, &r)
	testutil.Eq(t, "commit issues", r.Issues, want)
	testutil.Eq(t, "commit state after the rejected commit", f.CommitState(t, f.Group.ID), before)
}

// accepted commits w over HTTP, expecting a new commit whose check found nothing in the blueprints
// of want, and returns the commit ID.
func (f *fixture) accepted(t *testing.T, w bp.Workspace, want map[string]blueprintIssues) int64 {
	t.Helper()
	var r struct {
		Commit *struct {
			ID int64 `json:"id"`
		} `json:"commit"`
		Issues map[string]blueprintIssues `json:"issues"`
	}
	f.postCommit(t, w.WithMessage("应通过")).MustStatus(t, http.StatusCreated).JSON(t, &r)
	testutil.Eq(t, "commit issues", r.Issues, want)
	testutil.Eq(t, "head after the commit", f.HeadCommitID(t, f.Group.ID), r.Commit.ID)
	return r.Commit.ID
}

// blueprintGraph reads the graph of the blueprint with key in one commit.
func (f *fixture) blueprintGraph(t *testing.T, commitID int64, key string) blueprint.Graph {
	t.Helper()
	var c struct {
		Blueprints []struct {
			Key   string          `json:"key"`
			Graph blueprint.Graph `json:"graph"`
		} `json:"blueprints"`
	}
	f.Owner.Get(t, f.path("blueprint-commits", itoa64(commitID))).MustStatus(t, http.StatusOK).JSON(t, &c)
	for _, b := range c.Blueprints {
		if b.Key == key {
			return b.Graph
		}
	}
	t.Fatalf("commit %d has no blueprint %s", commitID, key)
	return blueprint.Graph{}
}

// withoutNode drops the node with id and the edges touching it from a blueprint bp built.
func withoutNode(b bp.Blueprint, id string) bp.Blueprint {
	g := b.Graph
	nodes := []blueprint.GraphNode{}
	for _, n := range g.Nodes {
		if n.ID != id {
			nodes = append(nodes, n)
		}
	}
	edges := []blueprint.Edge{}
	for _, e := range g.Edges {
		if e.From != id && e.To != id {
			edges = append(edges, e)
		}
	}
	b.Graph = blueprint.Graph{Schema: g.Schema, Nodes: nodes, Edges: edges}
	return b
}

// withoutRef clears the ref of the node with id: bp numbers every node it adds, but a start node,
// like the one the editor puts in a new sub blueprint, has none.
func withoutRef(b bp.Blueprint, id string) bp.Blueprint {
	g := b.Graph
	g.Nodes = append([]blueprint.GraphNode{}, g.Nodes...)
	for i := range g.Nodes {
		if g.Nodes[i].ID == id {
			g.Nodes[i].Ref = ""
			g.Nodes[i].Name = ""
		}
	}
	b.Graph = g
	return b
}

func kindsOf(g blueprint.Graph) []string {
	out := []string{}
	for _, n := range g.Nodes {
		out = append(out, n.ID+"/"+n.Kind)
	}
	return out
}

// US2 场景 1：子蓝图恰好一个开始节点：去掉它提交被拒（entry_missing @ graph），加第二个也被拒
// （entry_dup @ 第二个）；只有一个时提交通过，提交里的子蓝图就是这一个开始节点接出的线。
func TestUS2_S1_SubHasExactlyOneStartNode(t *testing.T) {
	t.Parallel()
	t.Run("恰好一个", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		k1 := bp.Sub("k1", bp.Message).Chain(bp.Record().Ref("r1"))
		c := f.accepted(t, bp.Body(nil).WithSub(k1).WithMain(bp.Chain(bp.Message, bp.Call("k1"))),
			map[string]blueprintIssues{"main": none, "k1": none})
		g := f.blueprintGraph(t, c, "k1")
		testutil.Eq(t, "nodes of k1", kindsOf(g), []string{"start/start", "r1/record_sink"})
		testutil.Eq(t, "edges of k1", g.Edges, []blueprint.Edge{{From: "start", Port: "out", To: "r1"}})
		var cfg struct {
			Event string `json:"event"`
		}
		if err := json.Unmarshal(g.Nodes[0].Config, &cfg); err != nil {
			t.Fatal(err)
		}
		testutil.Eq(t, "start node event", cfg.Event, "message")
	})
	t.Run("删掉开始节点", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		k1 := withoutNode(bp.Sub("k1", bp.Message).Chain(bp.Record().Ref("r1")), bp.StartID)
		f.rejected(t, bp.Body(nil).WithSub(k1), map[string]blueprintIssues{
			"main": none,
			"k1": {
				Errors:   []problem{{Location: "graph", Code: "entry_missing"}},
				Warnings: []problem{{Location: "nodes/r1", Code: "unreachable"}, {Location: "graph", Code: "uncalled"}},
			},
		})
	})
	t.Run("加第二个开始节点", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		k1 := withoutRef(bp.Sub("k1", bp.Message).Lines(
			bp.FromStart(bp.Record().Ref("r1")),
			bp.Loose(bp.StartNode(bp.Message).Ref("start2")),
		), "start2")
		f.rejected(t, bp.Body(nil).WithSub(k1), map[string]blueprintIssues{
			"main": none,
			"k1": {
				Errors:   []problem{{Location: "nodes/start2", Code: "entry_dup"}},
				Warnings: []problem{{Location: "graph", Code: "uncalled"}},
			},
		})
	})
}

// US2 场景 2：接消息事件的子蓝图，调用节点接在入群事件线上提交被拒（callee_event @ 调用节点）；
// 接在消息事件线上可以。
func TestUS2_S2_CallOnTheWrongEventRejected(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	k1 := bp.Sub("k1", bp.Message).Chain(bp.Record())
	f.rejected(t, bp.Body(nil).WithSub(k1).WithMain(bp.Chain(bp.MemberJoin, bp.Call("k1"))), map[string]blueprintIssues{
		"main": {Errors: []problem{{Location: "nodes/call1", Code: "callee_event"}}, Warnings: []problem{}},
		"k1":   none,
	})
	f.accepted(t, bp.Body(nil).WithSub(k1).WithMain(bp.Chain(bp.Message, bp.Call("k1"))), map[string]blueprintIssues{"main": none, "k1": none})
}

// US2 场景 8：子蓝图后来加了必填输入，只提交这张子蓝图：主蓝图没改，但它照样受检查（graph.md §4
// 「范围：改过的蓝图 + 主蓝图」），调用节点缺这个输入，问题报在主蓝图名下，提交被拒；填上才能提交。
func TestUS2_S8_NewRequiredInputBlocksTheCommit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	mg := bp.Chain(bp.Message, bp.Call("k1"), bp.Record())
	f.accepted(t, bp.Body(nil).WithSub(bp.Sub("k1", bp.Message).Chain(bp.AddLabels("x"))).WithMain(mg),
		map[string]blueprintIssues{"main": none, "k1": none})

	k1 := bp.Sub("k1", bp.Message, bp.PlainInput("kw", bp.TypeText).Required()).Chain(bp.AddLabels("x"))
	f.rejected(t, bp.HeadBody(t, f, f.Group.ID).WithSub(k1), map[string]blueprintIssues{
		"main": {Errors: []problem{{Location: "nodes/call1/inputs/i_kw", Code: "input_required", Param: "kw"}}, Warnings: []problem{}},
		"k1":   none,
	})

	filled := bp.Chain(bp.Message, bp.Call("k1").Const("i_kw", "价格"), bp.Record())
	f.accepted(t, bp.HeadBody(t, f, f.Group.ID).WithSub(k1).WithMain(filled), map[string]blueprintIssues{"main": none, "k1": none})
}

// US2 场景 11：子蓝图里放子蓝图节点、放消息源都被拒（kind_placement，放错地方只报这一条）；
// 节点面板的数据里这两种只能放在主蓝图。
func TestUS2_S11_MainOnlyKindsRejectedInSub(t *testing.T) {
	t.Parallel()
	t.Run("节点面板", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		var opts struct {
			NodeKinds []struct {
				Kind      string `json:"kind"`
				Placement string `json:"placement"`
			} `json:"node_kinds"`
		}
		f.Owner.Get(t, f.path("blueprint-options")).MustStatus(t, http.StatusOK).JSON(t, &opts)
		got := map[string]string{}
		for _, k := range opts.NodeKinds {
			switch k.Kind {
			case "event_source", "call_blueprint", "start", "stop":
				got[k.Kind] = k.Placement
			}
		}
		testutil.Eq(t, "placements", got, map[string]string{"event_source": "main", "call_blueprint": "main", "start": "sub", "stop": "sub"})
	})
	t.Run("子蓝图节点", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		k1 := bp.Sub("k1", bp.Message).Chain(bp.Record())
		k2 := bp.Sub("k2", bp.Message).Chain(bp.Call("k1"))
		f.rejected(t, bp.Body(nil).WithSub(k1).WithSub(k2).WithMain(bp.Chain(bp.Message, bp.Call("k1"), bp.Call("k2"))), map[string]blueprintIssues{
			"main": none,
			"k1":   none,
			"k2":   {Errors: []problem{{Location: "nodes/call1", Code: "kind_placement"}}, Warnings: []problem{}},
		})
	})
	t.Run("消息源", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		k2 := bp.Sub("k2", bp.Message).Lines(bp.FromStart(bp.Record()), bp.Loose(bp.MessageSource()))
		f.rejected(t, bp.Body(nil).WithSub(k2).WithMain(bp.Chain(bp.Message, bp.Call("k2"))), map[string]blueprintIssues{
			"main": none,
			"k2":   {Errors: []problem{{Location: "nodes/src1", Code: "kind_placement"}}, Warnings: []problem{}},
		})
	})
}

type subCount struct {
	BlueprintCount int `json:"blueprint_count"`
	BlueprintLimit int `json:"blueprint_limit"`
}

func (f *fixture) setSubLimit(t *testing.T, n int) {
	t.Helper()
	f.Root(t).Put(t, "/api/root/groups/"+itoa64(f.Group.ID)+"/limits", map[string]any{"blueprint_limit": n, "llm_upstream_limit": nil}).
		MustStatus(t, http.StatusOK)
}

// US2 场景 13：上限 2 时两张子蓝图加主蓝图能提交（主蓝图不计入），第三张被拒（limit @ graph，报在
// 新建的那张名下）；上限调到 1（比现有的少）：已有的不报、改已有的能提交、新建仍被拒，已有的
// 子蓝图照常运行。
func TestUS2_S13_SubLimit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.setSubLimit(t, 2)
	mg := bp.Chain(bp.Message, bp.Call("k1"), bp.Call("k2"))
	k1 := bp.Sub("k1", bp.Message).Chain(bp.Delete())
	k2 := bp.Sub("k2", bp.Message).Chain(bp.SendMessage("来自 k2", 0))
	f.accepted(t, bp.Body(nil).WithSub(k1).WithSub(k2).WithMain(mg), map[string]blueprintIssues{"main": none, "k1": none, "k2": none})
	testutil.Eq(t, "count at limit 2", testutil.Do[subCount](t, f.Owner, http.MethodGet, f.path("blueprints"), nil, http.StatusOK),
		subCount{BlueprintCount: 2, BlueprintLimit: 2})

	k3 := bp.Sub("k3", bp.Message).Chain(bp.Record())
	overLimit := map[string]blueprintIssues{
		"main": none,
		"k3":   {Errors: []problem{{Location: "graph", Code: "limit"}}, Warnings: []problem{{Location: "graph", Code: "uncalled"}}},
	}
	f.rejected(t, bp.HeadBody(t, f, f.Group.ID).WithSub(k3), overLimit)

	f.setSubLimit(t, 1)
	testutil.Eq(t, "count at limit 1", testutil.Do[subCount](t, f.Owner, http.MethodGet, f.path("blueprints"), nil, http.StatusOK),
		subCount{BlueprintCount: 2, BlueprintLimit: 1})
	chk := testutil.Do[checkResult](t, f.Owner, http.MethodPost, f.path("blueprint-check"), bp.HeadBody(t, f, f.Group.ID), http.StatusOK)
	testutil.Eq(t, "check of the head over the limit", chk.Blueprints, map[string]blueprintIssues{"main": none})
	k1v2 := bp.Sub("k1", bp.Message).Chain(bp.Delete(), bp.SendMessage("来自 k1 v2", 0))
	f.accepted(t, bp.HeadBody(t, f, f.Group.ID).WithSub(k1v2), map[string]blueprintIssues{"main": none, "k1": none})
	f.rejected(t, bp.HeadBody(t, f, f.Group.ID).WithSub(k3), overLimit)

	msg := f.say(user(memberID, "Dee"), "照常运行")
	f.TG.WaitFor("sendMessage", 2, waitFor)
	f.Settle(t)
	dels := f.TG.Calls("deleteMessage", f.Group.ChatID)
	testutil.Eq(t, "deleteMessage calls", len(dels), 1)
	testutil.Eq(t, "deleted message", dels[0].Params["message_id"], itoa(msg))
	var texts []string
	for _, c := range f.TG.Calls("sendMessage", f.Group.ChatID) {
		texts = append(texts, c.Params["text"])
	}
	testutil.Eq(t, "sent texts", texts, []string{"来自 k1 v2", "来自 k2"})
}
