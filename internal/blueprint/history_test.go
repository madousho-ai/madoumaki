//go:build integration

package blueprint

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil/testdb"
)

// History and Restore through the service, for the branches the HTTP E2E tests
// (internal/e2e/commits/history_test.go) do not reach.

type svcFixture struct {
	svc *Service
	db  *gorm.DB
	g   int64
	now time.Time
}

func newSvcFixture(t *testing.T) *svcFixture {
	t.Helper()
	db := testdb.Open(t)
	f := &svcFixture{db: db, now: fixtureAt}
	f.svc = New(Options{DB: db, Clock: func() time.Time { return f.now }})
	f.g = insertGroup(t, context.Background(), db, -1001000000001)
	return f
}

// labelMain is the main blueprint with the message line through one add-labels node.
func labelMain(label string) Graph {
	g := NewMainGraph()
	g.Nodes = append(g.Nodes, GraphNode{ID: "l1", Kind: nodes.KindAddLabels, Ref: "l1", Name: "l1", Pos: [2]float64{240, 0},
		Config: json.RawMessage(`{"labels":["` + label + `"]}`)})
	g.Edges = append(g.Edges, Edge{From: SourceNodeID(nodes.EventMessage), Port: nodes.PortOut, To: "l1"})
	return g
}

// labelSub is a sub blueprint on the message event: start → one add-labels node.
func labelSub(t *testing.T, label string) Graph {
	t.Helper()
	src, err := json.Marshal(nodes.DefaultSourceConfig(nodes.EventMessage))
	if err != nil {
		t.Fatal(err)
	}
	var sc map[string]json.RawMessage
	if err := json.Unmarshal(src, &sc); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"event": nodes.EventMessage, "inputs": []any{}, "enrich": sc["enrich"]})
	return Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{
		{ID: "st", Kind: nodes.KindStart, Config: cfg},
		{ID: "x1", Kind: nodes.KindAddLabels, Ref: "x1", Name: "x1", Pos: [2]float64{240, 0}, Config: json.RawMessage(`{"labels":["` + label + `"]}`)},
	}, Edges: []Edge{{From: "st", Port: nodes.PortOut, To: "x1"}}}
}

func body(base *int64, bps map[string]WorkspaceBlueprint, deleted ...string) WorkspaceBody {
	if deleted == nil {
		deleted = []string{}
	}
	return WorkspaceBody{Base: base, Blueprints: bps, Deleted: deleted, Folders: map[string]string{}}
}

func mainOnly(g Graph) map[string]WorkspaceBlueprint {
	return map[string]WorkspaceBlueprint{MainKey: {Name: DefaultMainName, Graph: g}}
}

// commit commits req a minute after the previous one and returns the new commit's ID.
func (f *svcFixture) commit(t *testing.T, req WorkspaceBody) int64 {
	t.Helper()
	f.now = f.now.Add(time.Minute)
	r, err := f.svc.Commit(context.Background(), f.g, 1, req, "")
	if err != nil {
		t.Fatalf("commit: %v%s", err, issueList(err))
	}
	if r.Commit == nil {
		t.Fatal("commit wrote nothing")
	}
	return r.Commit.ID
}

func issueList(err error) string {
	var oe *OpError
	if !errors.As(err, &oe) || oe.Issues == nil {
		return ""
	}
	out := ""
	for k, b := range oe.Issues.Blueprints {
		for _, e := range b.Errors {
			out += "\n\t" + k + ": " + e.Field + " " + e.Code
		}
	}
	return out
}

func (f *svcFixture) commitIDs(t *testing.T) []int64 {
	t.Helper()
	var ids []int64
	if err := f.db.Model(&store.BlueprintCommit{}).Where("group_id = ?", f.g).Order("id").Pluck("id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

type historyView struct {
	ID           int64
	Kind         string
	Changed      []string
	RestoredFrom int64
	Mine         *historyView
}

func viewHistory(es []HistoryEntry) []historyView {
	out := []historyView{}
	for _, e := range es {
		v := historyView{ID: e.ID, Kind: e.Kind, Changed: e.Changed}
		if e.RestoredFrom != nil {
			v.RestoredFrom = *e.RestoredFrom
		}
		if e.Mine != nil {
			m := viewHistory([]HistoryEntry{*e.Mine})[0]
			v.Mine = &m
		}
		out = append(out, v)
	}
	return out
}

func (f *svcFixture) history(t *testing.T, cursor *int64, limit int) ([]historyView, *int64) {
	t.Helper()
	p, err := f.svc.History(context.Background(), f.g, cursor, limit)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	return viewHistory(p.Items), p.Next
}

func eqv[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Fatalf("%s:\n got %s\nwant %s", what, g, w)
	}
}

// A page ends where the limit says; its cursor is the next commit along first parents, and the last
// page has none. A cursor that is not one of the group's commits gives an empty page.
func TestHistoryPagesAndForeignCursors(t *testing.T) {
	f := newSvcFixture(t)
	c1 := f.commit(t, body(nil, mainOnly(labelMain("a"))))
	c2 := f.commit(t, body(&c1, mainOnly(labelMain("b"))))
	c3 := f.commit(t, body(&c2, mainOnly(labelMain("c"))))

	items, next := f.history(t, nil, 1)
	eqv(t, "first page", items, []historyView{{ID: c3, Kind: "normal", Changed: []string{"main"}}})
	eqv(t, "first cursor", next, &c2)
	items, next = f.history(t, &c2, 2)
	eqv(t, "last page", items, []historyView{{ID: c2, Kind: "normal", Changed: []string{"main"}}, {ID: c1, Kind: "normal", Changed: []string{"main"}}})
	eqv(t, "last cursor", next, (*int64)(nil))

	other := insertGroup(t, context.Background(), f.db, -1001000000002)
	o := &svcFixture{svc: f.svc, db: f.db, g: other, now: f.now}
	o1 := o.commit(t, body(nil, mainOnly(labelMain("x"))))
	for _, c := range []struct {
		name   string
		cursor int64
	}{{"another group's commit", o1}, {"no such commit", 987654321}} {
		t.Run(c.name, func(t *testing.T) {
			items, next := f.history(t, &c.cursor, 10)
			eqv(t, "items", items, []historyView{})
			eqv(t, "next", next, (*int64)(nil))
		})
	}

	empty := insertGroup(t, context.Background(), f.db, -1001000000003)
	p, err := f.svc.History(context.Background(), empty, nil, 10)
	if err != nil || len(p.Items) != 0 || p.Next != nil {
		t.Fatalf("history of a group that never committed = %+v, %v; want an empty last page", p, err)
	}
}

// A merge commit carries its "mine" commit P, whose changes are against P's own first parent; once
// P is cleaned up the merge commit has none. A commit whose first parent was cleaned up changed every
// blueprint it has.
func TestHistoryExpandsMergeCommitsAndCountsAGoneParentAsEmpty(t *testing.T) {
	f := newSvcFixture(t)
	ctx := context.Background()
	b := f.commit(t, body(nil, map[string]WorkspaceBlueprint{MainKey: {Name: DefaultMainName, Graph: labelMain("a")}, "k1": {Name: "子", Graph: labelSub(t, "a")}}))
	h := f.commit(t, body(&b, mainOnly(labelMain("b"))))
	_, items, err := store.GetCommit(ctx, f.db, f.g, h)
	if err != nil {
		t.Fatal(err)
	}
	var subItem, mainItem store.BlueprintCommitItem
	for _, it := range items {
		if it.Name == "子" {
			subItem = it
		} else {
			mainItem = it
		}
	}
	// P is "mine" on top of b, renaming k1; the merge commit M is on top of h with P as its second
	// parent, holding h's main and P's k1.
	renamed := subItem
	renamed.Name = "子2"
	p := &store.BlueprintCommit{GroupID: f.g, ParentID: &b, Kind: store.CommitKindMine, CommittedBy: 2, CreatedAt: f.now, SupersededAt: &f.now, Folders: `[]`, WiredEvents: `["message"]`}
	if err := store.InsertCommit(ctx, f.db, p, []store.BlueprintCommitItem{mainItemOf(t, f, b), renamed}); err != nil {
		t.Fatal(err)
	}
	m := &store.BlueprintCommit{GroupID: f.g, ParentID: &h, MergeParentID: &p.ID, Kind: store.CommitKindMerge, CommittedBy: 2, CreatedAt: f.now, Folders: `[]`, WiredEvents: `["message"]`}
	if err := store.InsertCommit(ctx, f.db, m, []store.BlueprintCommitItem{mainItem, renamed}); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.AdvanceHead(f.db, f.g, &h, m.ID); err != nil || !ok {
		t.Fatalf("advance head: %v %v", ok, err)
	}

	got, _ := f.history(t, nil, 10)
	eqv(t, "history with P", got, []historyView{
		{ID: m.ID, Kind: "merge", Changed: []string{"k1"}, Mine: &historyView{ID: p.ID, Kind: "mine", Changed: []string{"k1"}}},
		{ID: h, Kind: "normal", Changed: []string{"main"}},
		{ID: b, Kind: "normal", Changed: []string{"k1", "main"}},
	})

	if err := f.db.Delete(&store.BlueprintCommit{}, p.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Delete(&store.BlueprintCommit{}, b).Error; err != nil {
		t.Fatal(err)
	}
	got, _ = f.history(t, nil, 10)
	eqv(t, "history without P and b", got, []historyView{
		{ID: m.ID, Kind: "merge", Changed: []string{"k1"}},
		{ID: h, Kind: "normal", Changed: []string{"k1", "main"}},
	})
}

func mainItemOf(t *testing.T, f *svcFixture, commitID int64) store.BlueprintCommitItem {
	t.Helper()
	_, items, err := store.GetCommit(context.Background(), f.db, f.g, commitID)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Name == DefaultMainName {
			return it
		}
	}
	t.Fatalf("commit %d has no main item", commitID)
	return store.BlueprintCommitItem{}
}

// Going back to the head itself changes nothing: no commit is written (commits.md §1, content equal
// to the head).
func TestRestoreOfTheHeadWritesNothing(t *testing.T) {
	f := newSvcFixture(t)
	c1 := f.commit(t, body(nil, mainOnly(labelMain("a"))))
	r, err := f.svc.Restore(context.Background(), f.g, 1, c1, c1)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	eqv(t, "commit", r.Commit, (*HeadView)(nil))
	eqv(t, "commits", f.commitIDs(t), []int64{c1})
}

// Going back to an old commit whose blueprints have the same content as the head's is also no
// change, even when the head holds that content in newer versions (a later commit wrote the same
// graph again): commits.md §1 compares content, not version rows.
func TestRestoreOfContentEqualToTheHeadWritesNothing(t *testing.T) {
	f := newSvcFixture(t)
	c1 := f.commit(t, body(nil, mainOnly(labelMain("a"))))
	c2 := f.commit(t, body(&c1, mainOnly(labelMain("b"))))
	c3 := f.commit(t, body(&c2, mainOnly(labelMain("a"))))
	r, err := f.svc.Restore(context.Background(), f.g, 1, c1, c3)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	eqv(t, "commit", r.Commit, (*HeadView)(nil))
	eqv(t, "commits", f.commitIDs(t), []int64{c1, c2, c3})
}

func TestRestoreOfAMissingCommitIsNotFound(t *testing.T) {
	f := newSvcFixture(t)
	c1 := f.commit(t, body(nil, mainOnly(labelMain("a"))))
	_, err := f.svc.Restore(context.Background(), f.g, 1, 987654321, c1)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Restore of a missing commit = %v, want store.ErrNotFound", err)
	}
	eqv(t, "commits", f.commitIDs(t), []int64{c1})
}

// research R14: a check or commit may change at most the sub blueprint limit + 1 blueprints and
// at most 50 nodes per blueprint; past that it is refused before anything is resolved.
func TestCheckSizeLimits(t *testing.T) {
	f := newSvcFixture(t)
	if err := f.db.Model(&store.Group{}).Where("id = ?", f.g).Update("blueprint_limit", 2).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	nodesN := func(n int) Graph {
		g := NewMainGraph()
		for i := len(g.Nodes); i < n; i++ {
			id := "l" + string(rune('a'+i/26)) + string(rune('a'+i%26))
			g.Nodes = append(g.Nodes, GraphNode{ID: id, Kind: nodes.KindAddLabels, Ref: id, Config: json.RawMessage(`{"labels":["x"]}`)})
		}
		return g
	}
	sub := func() WorkspaceBlueprint { return WorkspaceBlueprint{Name: "子", Graph: labelSub(t, "x")} }
	tooMany := FieldError{Field: "blueprints", Code: "too_many"}
	nodesOf := func(k string) FieldError {
		return FieldError{Field: "blueprints/" + k + "/graph/nodes", Code: "too_many_nodes"}
	}
	for _, c := range []struct {
		name string
		bps  map[string]WorkspaceBlueprint
		want []FieldError
	}{
		{"limit + 1 blueprints", map[string]WorkspaceBlueprint{MainKey: {Name: DefaultMainName, Graph: labelMain("a")}, "k1": sub(), "k2": sub()}, nil},
		{"limit + 2 blueprints", map[string]WorkspaceBlueprint{MainKey: {Name: DefaultMainName, Graph: labelMain("a")}, "k1": sub(), "k2": sub(), "k3": sub()}, []FieldError{tooMany}},
		{"50 nodes", mainOnly(nodesN(50)), nil},
		{"51 nodes", mainOnly(nodesN(51)), []FieldError{nodesOf("main")}},
		{"both, sorted by key", map[string]WorkspaceBlueprint{
			MainKey: {Name: DefaultMainName, Graph: nodesN(51)}, "k1": {Name: "子", Graph: nodesN(51)}, "k2": sub(), "k3": sub(),
		}, []FieldError{tooMany, nodesOf("k1"), nodesOf("main")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, checkErr := f.svc.Check(ctx, f.g, body(nil, c.bps))
			before := f.commitIDs(t)
			f.now = f.now.Add(time.Minute)
			_, commitErr := f.svc.Commit(ctx, f.g, 1, body(nil, c.bps), "")
			for _, e := range []struct {
				op  string
				err error
			}{{"check", checkErr}, {"commit", commitErr}} {
				var oe *OpError
				isSize := errors.As(e.err, &oe) && oe.Reason == ReasonInvalidInput
				var got []FieldError
				if isSize {
					got = oe.Fields
				}
				eqv(t, e.op+" size errors", got, c.want)
			}
			if c.want != nil {
				eqv(t, "commits after a refused commit", f.commitIDs(t), before)
			}
		})
	}
}
