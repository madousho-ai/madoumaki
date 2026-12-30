//go:build integration

package blueprint_test

import (
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

type problem struct {
	Location string `json:"location"`
	Code     string `json:"code"`
	From     *int   `json:"from"`
	To       *int   `json:"to"`
	Param    string `json:"param"`
}

type checkResult struct {
	Errors []problem `json:"errors"`
}

// humaError is a saved graph's 422 body: each graph error is one detail, its code in message.
type humaError struct {
	Errors []struct {
		Location string `json:"location"`
		Message  string `json:"message"`
		Value    *struct {
			From  *int   `json:"from"`
			To    *int   `json:"to"`
			Param string `json:"param"`
		} `json:"value"`
	} `json:"errors"`
}

type blueprintDetail struct {
	ID      int64 `json:"id"`
	Version struct {
		Version int `json:"version"`
	} `json:"version"`
	Graph            blueprint.Graph `json:"graph"`
	PendingSendNodes []string        `json:"pending_send_nodes"`
}

func (f *fixture) blueprint(t *testing.T, id int64) blueprintDetail {
	t.Helper()
	return testutil.Do[blueprintDetail](t, f.Owner, http.MethodGet, bpPath(f, id), nil, http.StatusOK)
}

func (f *fixture) save(t *testing.T, c *testutil.Client, id int64, base int, g blueprint.Graph) *testutil.Resp {
	t.Helper()
	return c.Post(t, bpPath(f, id, "versions"), map[string]any{"base_version": base, "graph": g})
}

// BP-10 坏图保存不进去：环、走不到的节点、必接输入没接、引用不存在的 LLM上游各自定位到节点，版本号不变。
func TestBP10_InvalidGraphRejected(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	id := f.CreateBlueprint(t, f.Owner, f.Group.ID, "坏图", bp.Chain(bp.Message, bp.Record()))

	g := bp.Chain(bp.Message,
		bp.Condition(`src.message.text == "x"`).Ref("c1"),
		bp.AddLabels("a").Ref("l1"),
		bp.Decision(bp.Platform(999999, f.Preset), bp.YesNo("money", "钱")).Ref("d9"),
		bp.Record().Ref("r1").Wire("event", ""),
	)
	// bp only builds chains; a loop back and a loose node are added to its output by hand.
	g.Edges = append(g.Edges, blueprint.Edge{ID: "loop", From: blueprint.PortRef{Node: "r1", Port: "out"}, To: blueprint.PortRef{Node: "c1", Port: "in"}})
	loose := bp.Chain(bp.Message, bp.Stop().Ref("s9"))
	g.Nodes = append(g.Nodes, loose.Nodes[1])

	r := f.save(t, f.Owner, id, 1, g).MustReason(t, http.StatusUnprocessableEntity, blueprint.ReasonGraphInvalid)
	var body humaError
	r.JSON(t, &body)
	got := map[string][]string{}
	for _, e := range body.Errors {
		got[e.Message] = append(got[e.Message], e.Location)
	}
	want := map[string][]string{
		blueprint.CodeCycle:               {"nodes/c1", "nodes/l1", "nodes/d9", "nodes/r1"},
		blueprint.CodeUnreachable:         {"nodes/s9"},
		blueprint.CodeInputUnconnected:    {"nodes/r1/ports/event", "nodes/s9/ports/in"},
		blueprint.CodeLLMUpstreamNotFound: {"nodes/d9/config/llm_upstream"},
	}
	for code, locs := range want {
		if !slices.Equal(got[code], locs) {
			t.Errorf("errors with code %s at %v, want %v (all errors %+v)", code, got[code], locs, body.Errors)
		}
	}
	if v := f.blueprint(t, id).Version.Version; v != 1 {
		t.Fatalf("current version %d after the rejected save, want 1", v)
	}
}

// BP-11 检查接口和保存接口对同一个表达式错误给出同样的定位（522e0ff：huma 曾清掉 from/to/param）。
func TestBP11_CheckAndSaveAgree(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	id := f.CreateBlueprint(t, f.Owner, f.Group.ID, "表达式", bp.Chain(bp.Message, bp.Record()))
	g := bp.Chain(bp.Message, f.money().Ref("d1"), bp.Condition("d1.mony.prob >= 0.5").Ref("c1"), bp.Record())

	chk := testutil.Do[checkResult](t, f.Owner, http.MethodPost, f.path("blueprint-check"), map[string]any{"graph": g}, http.StatusOK)
	if len(chk.Errors) != 1 {
		t.Fatalf("check errors %+v, want exactly 1", chk.Errors)
	}
	ce := chk.Errors[0]
	if ce.Code != "expr_unknown_field" || ce.From == nil || *ce.From != 3 || ce.To == nil || *ce.To != 7 || ce.Param != "mony" {
		t.Fatalf("check error %+v (from %v to %v), want expr_unknown_field 3-7 param mony", ce, deref(ce.From), deref(ce.To))
	}

	var saved humaError
	f.save(t, f.Owner, id, 1, g).MustReason(t, http.StatusUnprocessableEntity, blueprint.ReasonGraphInvalid).JSON(t, &saved)
	if len(saved.Errors) != 1 {
		t.Fatalf("save errors %+v, want exactly 1", saved.Errors)
	}
	se := saved.Errors[0]
	if se.Location != ce.Location || se.Message != "expr_unknown_field" || se.Value == nil ||
		se.Value.From == nil || *se.Value.From != 3 || se.Value.To == nil || *se.Value.To != 7 || se.Value.Param != "mony" {
		t.Fatalf("save error %+v value %+v, want the check's %+v", se, se.Value, ce)
	}
}

// BP-17 蓝图数量上限：默认 10。
func TestBP17_BlueprintLimit(t *testing.T) {
	t.Parallel()
	create := func(t *testing.T, f *fixture, name string) *testutil.Resp {
		t.Helper()
		return f.Owner.Post(t, f.path("blueprints"), map[string]any{"name": name, "event": "message"})
	}
	t.Run("第 11 张被拒", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		for i := range 10 {
			create(t, f, "b"+itoa(i)).MustStatus(t, http.StatusCreated)
		}
		create(t, f, "b10").MustReason(t, http.StatusConflict, blueprint.ReasonLimitReached)
	})
	t.Run("第 10 张时并发建两张", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		for i := range 9 {
			create(t, f, "b"+itoa(i)).MustStatus(t, http.StatusCreated)
		}
		var wg sync.WaitGroup
		resps := make([]*testutil.Resp, 2)
		for i := range resps {
			wg.Go(func() { resps[i] = create(t, f, "race"+itoa(i)) })
		}
		wg.Wait()
		statuses := []int{resps[0].Status, resps[1].Status}
		slices.Sort(statuses)
		if !slices.Equal(statuses, []int{http.StatusCreated, http.StatusConflict}) {
			t.Fatalf("concurrent creates answered %v, want one 201 and one 409", statuses)
		}
		for _, r := range resps {
			if r.Status == http.StatusConflict && r.Reason != blueprint.ReasonLimitReached {
				t.Fatalf("409 reason %q, want %s", r.Reason, blueprint.ReasonLimitReached)
			}
		}
		if n := len(f.layoutBlueprints(t)); n != 10 {
			t.Fatalf("%d blueprints after the race, want 10", n)
		}
	})
	t.Run("超出后调低上限", func(t *testing.T) {
		t.Parallel()
		f := start(t, nil)
		live := f.enable(t, "live", bp.Chain(bp.Message, bp.Record()))
		create(t, f, "b1").MustStatus(t, http.StatusCreated)
		create(t, f, "b2").MustStatus(t, http.StatusCreated)
		f.Root(t).Put(t, "/api/root/groups/"+itoa64(f.Group.ID)+"/limits", map[string]any{"blueprint_limit": 1, "llm_upstream_limit": nil}).
			MustStatus(t, http.StatusOK)

		f.save(t, f.Owner, live, 1, bp.Chain(bp.Message, bp.AddLabels("v2"), bp.Record())).MustStatus(t, http.StatusCreated)
		create(t, f, "b3").MustReason(t, http.StatusConflict, blueprint.ReasonLimitReached)
		f.say(user(memberID, "Dee"), "still runs")
		if d := f.waitRecord(t, 1); d.BlueprintID != live || d.Version != 2 || !slices.Equal(d.Labels, []string{"v2"}) {
			t.Fatalf("record blueprint %d version %d labels %v, want %d, 2, [v2]", d.BlueprintID, d.Version, d.Labels, live)
		}
	})
}

func (f *fixture) layoutBlueprints(t *testing.T) []int64 {
	t.Helper()
	var l struct {
		Folders []struct {
			Blueprints []struct {
				ID int64 `json:"id"`
			} `json:"blueprints"`
		} `json:"folders"`
	}
	f.Owner.Get(t, f.path("blueprints")).MustStatus(t, http.StatusOK).JSON(t, &l)
	var ids []int64
	for _, fo := range l.Folders {
		for _, b := range fo.Blueprints {
			ids = append(ids, b.ID)
		}
	}
	return ids
}
