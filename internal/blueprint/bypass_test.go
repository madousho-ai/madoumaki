//go:build integration

package blueprint

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil/testdb"
)

// Bypass rows, the list and the commit's row cleanup all read the head commit from the database, so these
// run under the integration tag like resolve_test.go. The head is written through Commit.

type bypassFixture struct {
	svc     *Service
	groupID int64
	ids     map[string]int64
}

type bypassRow struct {
	Node   string
	Callee int64
	By     int64
	At     time.Time
}

func bpCall(id, key string) GraphNode {
	return GraphNode{ID: id, Kind: "call_blueprint", Name: id, Ref: id, Config: json.RawMessage(`{"blueprint":"` + key + `"}`)}
}

func bpStartOnly() Graph {
	return Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{
		{ID: "st", Kind: "start", Config: json.RawMessage(`{"event":"message","inputs":[]}`)},
	}, Edges: []Edge{}}
}

// bpMain is the main blueprint: message → c1 (calls c1Callee) → c2 (calls c2Callee) → d1.
func bpMain(c1Callee, c2Callee string) Graph {
	return Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{
		{ID: "message", Kind: "event_source", Config: json.RawMessage(`{}`)},
		bpCall("c1", c1Callee), bpCall("c2", c2Callee),
		{ID: "d1", Kind: "delete_message", Name: "删除", Ref: "a1", Config: json.RawMessage(`{}`),
			Inputs: map[string]nodes.Input{"message": {Ref: "evt.message"}}},
	}, Edges: []Edge{{From: "message", Port: "out", To: "c1"}, {From: "c1", Port: "out", To: "c2"}, {From: "c2", Port: "out", To: "d1"}}}
}

func (f *bypassFixture) commit(t *testing.T, blueprints map[string]WorkspaceBlueprint) {
	t.Helper()
	ctx := context.Background()
	h, err := store.GetHeadCommitID(ctx, f.svc.o.DB, f.groupID)
	if err != nil {
		t.Fatalf("head: %v", err)
	}
	res, err := f.svc.Commit(ctx, f.groupID, 1, WorkspaceBody{Base: h, Blueprints: blueprints, Folders: map[string]string{}}, "")
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if res.Commit == nil {
		t.Fatalf("commit wrote nothing")
	}
}

// seedBypass commits a main blueprint calling ka from c1 and kb from c2.
func seedBypass(t *testing.T) *bypassFixture {
	t.Helper()
	ctx := context.Background()
	db := testdb.Open(t)
	f := &bypassFixture{svc: New(Options{DB: db, Clock: func() time.Time { return fixtureAt }}), ids: map[string]int64{}}
	f.groupID = insertGroup(t, ctx, db, -1001000000002)
	f.commit(t, map[string]WorkspaceBlueprint{
		MainKey: {Name: "主蓝图", Graph: bpMain("ka", "kb")},
		"ka":    {Name: "广告检测", Graph: bpStartOnly()},
		"kb":    {Name: "欢迎", Graph: bpStartOnly()},
	})
	for _, k := range []string{"ka", "kb"} {
		b, err := store.GetBlueprintByKey(ctx, db, f.groupID, k)
		if err != nil {
			t.Fatalf("blueprint %s: %v", k, err)
		}
		f.ids[k] = b.ID
	}
	return f
}

func (f *bypassFixture) rows(t *testing.T) []bypassRow {
	t.Helper()
	bs, err := store.ListBypasses(context.Background(), f.svc.o.DB, f.groupID)
	if err != nil {
		t.Fatalf("list bypasses: %v", err)
	}
	out := []bypassRow{}
	for _, b := range bs {
		out = append(out, bypassRow{Node: b.NodeID, Callee: b.CalleeBlueprintID, By: b.SetBy, At: b.SetAt.UTC()})
	}
	return out
}

func (f *bypassFixture) set(t *testing.T, node string, on bool) {
	t.Helper()
	if err := f.svc.SetBypass(context.Background(), f.groupID, node, on, 42); err != nil {
		t.Fatalf("SetBypass(%s, %v) = %v, want nil", node, on, err)
	}
}

func (f *bypassFixture) listed(t *testing.T) []string {
	t.Helper()
	v, err := f.svc.List(context.Background(), f.groupID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return v.Bypasses
}

func assertRows(t *testing.T, got, want []bypassRow) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("bypass rows = %+v, want %+v", got, want)
	}
}

func TestSetBypassOnWritesOneRowWithTheCalleeWhoAndWhen(t *testing.T) {
	f := seedBypass(t)

	f.set(t, "c1", true)
	f.set(t, "c1", true)

	assertRows(t, f.rows(t), []bypassRow{{Node: "c1", Callee: f.ids["ka"], By: 42, At: fixtureAt}})
}

func TestSetBypassOffDeletesTheRowAndIsFineWhenThereIsNone(t *testing.T) {
	f := seedBypass(t)
	f.set(t, "c1", true)
	f.set(t, "c2", true)

	f.set(t, "c1", false)
	f.set(t, "c1", false)

	assertRows(t, f.rows(t), []bypassRow{{Node: "c2", Callee: f.ids["kb"], By: 42, At: fixtureAt}})
}

func TestSetBypassRejectsNodesThatAreNotCallNodesOfTheHeadMainBlueprint(t *testing.T) {
	cases := []struct{ name, node string }{
		{"not in the main blueprint", "zz"},
		{"a delete node", "d1"},
		{"an event source", "message"},
		{"the start node of a sub blueprint", "st"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := seedBypass(t)

			for _, on := range []bool{true, false} {
				if err := f.svc.SetBypass(context.Background(), f.groupID, c.node, on, 42); !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("SetBypass(%s, %v) = %v, want store.ErrNotFound", c.node, on, err)
				}
			}
			assertRows(t, f.rows(t), []bypassRow{})
		})
	}
}

func TestSetBypassWithoutAHeadCommitIsNotFound(t *testing.T) {
	ctx := context.Background()
	db := testdb.Open(t)
	svc := New(Options{DB: db, Clock: func() time.Time { return fixtureAt }})
	groupID := insertGroup(t, ctx, db, -1001000000003)

	if err := svc.SetBypass(ctx, groupID, "c1", true, 42); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("SetBypass = %v, want store.ErrNotFound", err)
	}
}

// A row set while c1 called ka stays after c1 is changed to call kb, but takes no effect and is not
// listed; turning bypass on again records the new callee.
func TestABypassSetForAnEarlierCalleeIsNotListedUntilSetAgain(t *testing.T) {
	f := seedBypass(t)
	f.set(t, "c1", true)
	f.set(t, "c2", true)
	if got, want := f.listed(t), []string{"c1", "c2"}; !slices.Equal(got, want) {
		t.Fatalf("listed bypasses = %v, want %v", got, want)
	}

	f.commit(t, map[string]WorkspaceBlueprint{MainKey: {Name: "主蓝图", Graph: bpMain("kb", "kb")}})

	assertRows(t, f.rows(t), []bypassRow{
		{Node: "c1", Callee: f.ids["ka"], By: 42, At: fixtureAt},
		{Node: "c2", Callee: f.ids["kb"], By: 42, At: fixtureAt},
	})
	if got, want := f.listed(t), []string{"c2"}; !slices.Equal(got, want) {
		t.Fatalf("listed bypasses after c1 changed callee = %v, want %v", got, want)
	}

	f.set(t, "c1", true)

	assertRows(t, f.rows(t), []bypassRow{
		{Node: "c1", Callee: f.ids["kb"], By: 42, At: fixtureAt},
		{Node: "c2", Callee: f.ids["kb"], By: 42, At: fixtureAt},
	})
	if got, want := f.listed(t), []string{"c1", "c2"}; !slices.Equal(got, want) {
		t.Fatalf("listed bypasses after setting c1 again = %v, want %v", got, want)
	}
}

func TestCommitDeletesOnlyTheBypassRowsOfNodesGoneFromTheMainBlueprint(t *testing.T) {
	t.Run("a call node removed", func(t *testing.T) {
		f := seedBypass(t)
		f.set(t, "c1", true)
		f.set(t, "c2", true)
		g := bpMain("ka", "kb")
		g.Nodes = slices.DeleteFunc(g.Nodes, func(n GraphNode) bool { return n.ID == "c2" })
		g.Edges = []Edge{{From: "message", Port: "out", To: "c1"}, {From: "c1", Port: "out", To: "d1"}}

		f.commit(t, map[string]WorkspaceBlueprint{MainKey: {Name: "主蓝图", Graph: g}, "kb": {Name: "欢迎", Graph: bpStartOnly()}})

		assertRows(t, f.rows(t), []bypassRow{{Node: "c1", Callee: f.ids["ka"], By: 42, At: fixtureAt}})
	})
	t.Run("only a sub blueprint changed", func(t *testing.T) {
		f := seedBypass(t)
		f.set(t, "c1", true)
		f.set(t, "c2", true)
		ka := bpStartOnly()
		ka.Nodes = append(ka.Nodes, GraphNode{ID: "x1", Kind: "stop", Name: "停", Ref: "s1", Config: json.RawMessage(`{}`)})
		ka.Edges = []Edge{{From: "st", Port: "out", To: "x1"}}

		f.commit(t, map[string]WorkspaceBlueprint{"ka": {Name: "广告检测", Graph: ka}})

		assertRows(t, f.rows(t), []bypassRow{
			{Node: "c1", Callee: f.ids["ka"], By: 42, At: fixtureAt},
			{Node: "c2", Callee: f.ids["kb"], By: 42, At: fixtureAt},
		})
	})
}
