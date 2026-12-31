package blueprint

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/nodes"
)

// cloneSet copies s deep enough to edit nodes, edges and maps of the copy.
func cloneSet(s Set) Set {
	out := Set{Base: s.Base, Folders: maps.Clone(s.Folders), Blueprints: map[string]SetBlueprint{}}
	for k, b := range s.Blueprints {
		b.Graph.Nodes = slices.Clone(b.Graph.Nodes)
		b.Graph.Edges = slices.Clone(b.Graph.Edges)
		out.Blueprints[k] = b
	}
	return out
}

// edit changes blueprint key of a copy of s.
func edit(s Set, key string, f func(*SetBlueprint)) Set {
	out := cloneSet(s)
	b := out.Blueprints[key]
	f(&b)
	out.Blueprints[key] = b
	return out
}

func nodeAt(b *SetBlueprint, id string) *GraphNode {
	for i := range b.Graph.Nodes {
		if b.Graph.Nodes[i].ID == id {
			return &b.Graph.Nodes[i]
		}
	}
	panic("no node " + id)
}

func rawOrNil(s string) json.RawMessage {
	if s == "" {
		return nil
	}
	return json.RawMessage(s)
}

func fc(field, before, after string) FieldChange {
	return FieldChange{Field: field, Before: rawOrNil(before), After: rawOrNil(after)}
}

// order is fc for the order path of a list kept by ID.
func order(field, before, after string) FieldChange {
	c := fc(field, before, after)
	c.Order = true
	return c
}

func eqDiff(t *testing.T, what string, got, want SetDiff) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.MarshalIndent(got, "", " ")
		w, _ := json.MarshalIndent(want, "", " ")
		t.Fatalf("%s:\n got %s\nwant %s", what, g, w)
	}
}

func mainDiff(nodes []NodeDiff, edges []EdgeDiff) SetDiff {
	if nodes == nil {
		nodes = []NodeDiff{}
	}
	if edges == nil {
		edges = []EdgeDiff{}
	}
	return SetDiff{Folders: []FolderDiff{}, Blueprints: []BlueprintDiff{
		{Key: MainKey, Change: ChangeChanged, Fields: []FieldChange{}, Nodes: nodes, Edges: edges},
	}}
}

func TestDiffOfEqualSetsIsEmpty(t *testing.T) {
	a := sampleSet()
	b := edit(a, MainKey, func(b *SetBlueprint) {
		nodeAt(b, "d1").Config = json.RawMessage(`{"blocks":["text"],"llm_upstream":{"kind":"platform","id":7},"model":{"preset_id":8},
			"questions":[{"options":[],"instructions":"是广告吗","type":"yes_no","name":"ad"},{"name":"price","type":"yes_no","instructions":"在问价吗","options":[]}]}`)
	})
	eqDiff(t, "diff", DiffSets(a, b), SetDiff{Folders: []FolderDiff{}, Blueprints: []BlueprintDiff{}})
}

func TestDiffOfOneListItemChanged(t *testing.T) {
	a := sampleSet()
	b := edit(a, MainKey, func(b *SetBlueprint) {
		nodeAt(b, "d1").Config = json.RawMessage(`{"questions":[{"name":"ad","type":"yes_no","instructions":"是不是广告","options":[]},{"type":"yes_no","name":"price","options":[],"instructions":"在问价吗"}],
		  "model":{"preset_id":8},"llm_upstream":{"id":7,"kind":"platform"},"blocks":["text"]}`)
	})
	eqDiff(t, "diff", DiffSets(a, b), mainDiff([]NodeDiff{{ID: "d1", Kind: nodes.KindDecision, Change: ChangeChanged, Fields: []FieldChange{
		fc("config/questions/ad", `{"instructions":"是广告吗","name":"ad","options":[],"type":"yes_no"}`, `{"instructions":"是不是广告","name":"ad","options":[],"type":"yes_no"}`),
	}}}, nil))
}

// Reordering a list kept by ID changes only its order path, not its items, and the change says so.
func TestDiffOfAListReordered(t *testing.T) {
	a := sampleSet()
	b := edit(a, MainKey, func(b *SetBlueprint) {
		nodeAt(b, "sw1").Config = json.RawMessage(`{"branches":[{"id":"b2","name":"举报","expr":"true"},{"id":"b1","name":"帮助","expr":"evt.message.text == \"/help\""}]}`)
	})
	eqDiff(t, "diff", DiffSets(a, b), mainDiff([]NodeDiff{{ID: "sw1", Kind: nodes.KindSwitch, Change: ChangeChanged, Fields: []FieldChange{
		order("config/branches", `["b1","b2"]`, `["b2","b1"]`),
	}}}, nil))
}

func TestDiffOfAMovedNodeIsMarkedAsPosition(t *testing.T) {
	a := sampleSet()
	b := edit(a, MainKey, func(b *SetBlueprint) { nodeAt(b, "c1").Pos = [2]float64{300, 40} })
	pos := fc("pos", `[240,0]`, `[300,40]`)
	pos.Position = true
	eqDiff(t, "diff", DiffSets(a, b), mainDiff([]NodeDiff{{ID: "c1", Kind: nodes.KindCondition, Change: ChangeChanged, Fields: []FieldChange{pos}}}, nil))
}

func TestDiffOfAnAddedNodeAndEdge(t *testing.T) {
	a := sampleSet()
	b := edit(a, MainKey, func(b *SetBlueprint) {
		b.Graph.Nodes = append(b.Graph.Nodes, gnode("n9", nodes.KindStop, "s1", 960, 0, ""))
		b.Graph.Edges = append(b.Graph.Edges, Edge{From: "sw1", Port: "b2", To: "n9"})
	})
	pos := fc("pos", "", `[960,0]`)
	pos.Position = true
	eqDiff(t, "diff", DiffSets(a, b), mainDiff(
		[]NodeDiff{{ID: "n9", Kind: nodes.KindStop, Change: ChangeAdded, Fields: []FieldChange{fc("kind", "", `"stop"`), fc("name", "", `"s1"`), pos, fc("ref", "", `"s1"`)}}},
		[]EdgeDiff{{From: "sw1", Port: "b2", Change: ChangeAdded, Before: "", After: "n9"}},
	))
}

func TestDiffOfARemovedNodeAndTheEdgesToIt(t *testing.T) {
	a := sampleSet()
	b := edit(a, MainKey, func(b *SetBlueprint) {
		b.Graph.Nodes = slices.DeleteFunc(b.Graph.Nodes, func(n GraphNode) bool { return n.ID == "call1" })
		b.Graph.Edges = slices.DeleteFunc(b.Graph.Edges, func(e Edge) bool { return e.To == "call1" })
	})
	pos := fc("pos", `[720,0]`, "")
	pos.Position = true
	eqDiff(t, "diff", DiffSets(a, b), mainDiff(
		[]NodeDiff{{ID: "call1", Kind: nodes.KindCallBlueprint, Change: ChangeRemoved, Fields: []FieldChange{
			fc("config/blueprint", `"k1"`, ""), fc("inputs/i_kw", `{"const":"价格"}`, ""), fc("inputs/i_target", `{"ref":"evt.message"}`, ""),
			fc("kind", `"call_blueprint"`, ""), fc("name", `"call1"`, ""), pos, fc("ref", `"call1"`, ""),
		}}},
		[]EdgeDiff{
			{From: "d1", Port: "out", Change: ChangeRemoved, Before: "call1", After: ""},
			{From: "sw1", Port: "b1", Change: ChangeRemoved, Before: "call1", After: ""},
		},
	))
}

func TestDiffOfAnEdgePointedElsewhere(t *testing.T) {
	a := sampleSet()
	b := edit(a, MainKey, func(b *SetBlueprint) {
		for i := range b.Graph.Edges {
			if b.Graph.Edges[i].From == "c1" && b.Graph.Edges[i].Port == "no" {
				b.Graph.Edges[i].To = "call1"
			}
		}
	})
	eqDiff(t, "diff", DiffSets(a, b), mainDiff(nil, []EdgeDiff{{From: "c1", Port: "no", Change: ChangeChanged, Before: "sw1", After: "call1"}}))
}

func TestDiffOfABlueprintRenamedAndTakenOutOfItsFolder(t *testing.T) {
	a := sampleSet()
	b := edit(a, "k1", func(b *SetBlueprint) { b.Name, b.Folder = "广告识别", "" })
	eqDiff(t, "diff", DiffSets(a, b), SetDiff{Folders: []FolderDiff{}, Blueprints: []BlueprintDiff{{
		Key: "k1", Change: ChangeChanged, Nodes: []NodeDiff{}, Edges: []EdgeDiff{},
		Fields: []FieldChange{fc("folder", `"f1"`, ""), fc("name", `"广告检测"`, `"广告识别"`)},
	}}})

	c := edit(a, "k1", func(b *SetBlueprint) { b.Folder = "f2" })
	eqDiff(t, "moved to another folder", DiffSets(a, c), SetDiff{Folders: []FolderDiff{}, Blueprints: []BlueprintDiff{{
		Key: "k1", Change: ChangeChanged, Nodes: []NodeDiff{}, Edges: []EdgeDiff{}, Fields: []FieldChange{fc("folder", `"f1"`, `"f2"`)},
	}}})
}

func TestDiffOfAddedAndRemovedBlueprints(t *testing.T) {
	a := sampleSet()
	added := cloneSet(a)
	added.Blueprints["k2"] = SetBlueprint{Name: "欢迎", Graph: graphOf([]GraphNode{gnode("st", nodes.KindStart, "", 0, 0, `{"event":"member_join"}`)})}
	stPos := fc("pos", "", `[0,0]`)
	stPos.Position = true
	eqDiff(t, "added", DiffSets(a, added), SetDiff{Folders: []FolderDiff{}, Blueprints: []BlueprintDiff{{
		Key: "k2", Change: ChangeAdded, Fields: []FieldChange{fc("name", "", `"欢迎"`)}, Edges: []EdgeDiff{},
		Nodes: []NodeDiff{{ID: "st", Kind: nodes.KindStart, Change: ChangeAdded, Fields: []FieldChange{fc("config/event", "", `"member_join"`), fc("kind", "", `"start"`), stPos}}},
	}}})

	removed := cloneSet(a)
	delete(removed.Blueprints, "k1")
	pos := func(v string) FieldChange { p := fc("pos", v, ""); p.Position = true; return p }
	eqDiff(t, "removed", DiffSets(a, removed), SetDiff{Folders: []FolderDiff{}, Blueprints: []BlueprintDiff{{
		Key: "k1", Change: ChangeRemoved, Fields: []FieldChange{fc("folder", `"f1"`, ""), fc("name", `"广告检测"`, "")},
		Edges: []EdgeDiff{{From: "st", Port: "out", Change: ChangeRemoved, Before: "x1", After: ""}},
		Nodes: []NodeDiff{
			{ID: "st", Kind: nodes.KindStart, Change: ChangeRemoved, Fields: []FieldChange{
				fc("config/enrich", `{}`, ""), fc("config/event", `"message"`, ""), order("config/inputs", `["i_target","i_kw"]`, ""),
				fc("config/inputs/i_kw", `{"default":"x","help":"","id":"i_kw","name":"关键词","required":false,"type":"text"}`, ""),
				fc("config/inputs/i_target", `{"help":"","id":"i_target","name":"目标","required":true,"type":"message"}`, ""),
				fc("kind", `"start"`, ""), pos(`[0,0]`),
			}},
			{ID: "x1", Kind: nodes.KindAddLabels, Change: ChangeRemoved, Fields: []FieldChange{
				fc("config/labels", `["spam"]`, ""), fc("kind", `"add_labels"`, ""), fc("name", `"x1"`, ""), pos(`[240,0]`), fc("ref", `"x1"`, ""),
			}},
		},
	}}})
}

func TestDiffOfFolders(t *testing.T) {
	a := cloneSet(sampleSet())
	a.Folders["f3"] = "旧的"
	b := cloneSet(a)
	b.Folders = map[string]string{"f1": "反广告", "f2": "迎新"}
	eqDiff(t, "diff", DiffSets(a, b), SetDiff{Blueprints: []BlueprintDiff{}, Folders: []FolderDiff{
		{Key: "f1", Change: ChangeChanged, Before: "反垃圾", After: "反广告"},
		{Key: "f2", Change: ChangeAdded, Before: "", After: "迎新"},
		{Key: "f3", Change: ChangeRemoved, Before: "旧的", After: ""},
	}})
}

// Blueprints come by key, nodes by ID, fields and edges by path, whatever the map order.
func TestDiffOrderIsStable(t *testing.T) {
	a := sampleSet()
	b := edit(a, MainKey, func(b *SetBlueprint) {
		nodeAt(b, "sw1").Pos = [2]float64{1, 1}
		nodeAt(b, "c1").Name = "管理员"
		b.Graph.Nodes = append(b.Graph.Nodes, gnode("a0", nodes.KindStop, "s1", 0, 0, ""))
	})
	b = edit(b, "k1", func(b *SetBlueprint) { b.Name = "改名" })
	b.Blueprints["k0"] = SetBlueprint{Name: "新", Graph: graphOf([]GraphNode{})}
	first := DiffSets(a, b)
	keys, ids := []string{}, []string{}
	for _, d := range first.Blueprints {
		keys = append(keys, d.Key)
	}
	for _, n := range first.Blueprints[2].Nodes {
		ids = append(ids, n.ID)
	}
	if !slices.Equal(keys, []string{"k0", "k1", "main"}) || !slices.Equal(ids, []string{"a0", "c1", "sw1"}) {
		t.Fatalf("blueprints %q, main nodes %q; want [k0 k1 main] and [a0 c1 sw1]", keys, ids)
	}
	for range 20 {
		eqDiff(t, "repeated diff", DiffSets(a, b), first)
	}
}
