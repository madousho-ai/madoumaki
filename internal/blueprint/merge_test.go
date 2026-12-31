package blueprint

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/madousho-ai/madoumaki/internal/nodes"
)

// T112: Merge(B, H, M) of contracts/commits.md §3 on fixed sets. B is the base, H the head ("theirs"),
// M the workspace ("mine"). Every expected set is B with the listed edits written out by hand; sets
// compare by content (canonSet), conflicts by path and the three canonical values.

const (
	swBranches = `{"branches":[{"id":"b1","name":"帮助","expr":"evt.message.text == \"/help\""},` +
		`{"id":"b2","name":"举报","expr":"true"},{"id":"b3","name":"其他","expr":"evt.message.text == \"/x\""}]}`
	dConfig = `{"questions":[{"name":"ad","type":"yes_no","instructions":"是广告吗","options":[]},` +
		`{"name":"price","type":"yes_no","instructions":"在问价吗","options":[]}],` +
		`"model":{"preset_id":8},"llm_upstream":{"id":7,"kind":"platform"},"blocks":["text"]}`
	stConfig = `{"event":"message","enrich":{},"inputs":[` +
		`{"id":"i_target","name":"目标","type":"message","required":true,"help":""},` +
		`{"id":"i_kw","name":"关键词","type":"text","required":false,"help":"","default":"x"}]}`
)

// mergeBase is B: the main blueprint message → c1 (yes → d1 → call1, no → sw1 (b1 → call1)), with an
// unconnected l5; sub blueprint k1 (st → x1) in folder f1.
func mergeBase() Set {
	c1 := gnode("c1", nodes.KindCondition, "c1", 240, 0, `{"expr":"evt.sender.is_admin"}`)
	d1 := withInputs(gnode("d1", nodes.KindDecision, "d1", 480, 0, dConfig), map[string]nodes.Input{"material": {Ref: "evt.message"}})
	sw := gnode("sw1", nodes.KindSwitch, "sw1", 480, 160, swBranches)
	call := withInputs(gnode("call1", nodes.KindCallBlueprint, "call1", 720, 0, `{"blueprint":"k1"}`),
		map[string]nodes.Input{"i_target": {Ref: "evt.message"}, "i_kw": {Const: json.RawMessage(`"价格"`)}})
	l5 := gnode("l5", nodes.KindAddLabels, "l5", 960, 160, `{"labels":["spam"]}`)
	main := graphOf([]GraphNode{gnode("message", nodes.KindEventSource, "", 0, 0, `{"enrich":{"references":false}}`), c1, d1, sw, call, l5},
		Edge{From: "message", Port: "out", To: "c1"}, Edge{From: "c1", Port: "yes", To: "d1"}, Edge{From: "c1", Port: "no", To: "sw1"},
		Edge{From: "d1", Port: "out", To: "call1"}, Edge{From: "sw1", Port: "b1", To: "call1"})
	sub := graphOf([]GraphNode{gnode("st", nodes.KindStart, "", 0, 0, stConfig), gnode("x1", nodes.KindAddLabels, "x1", 240, 0, `{"labels":["spam"]}`)},
		Edge{From: "st", Port: "out", To: "x1"})
	return Set{
		Folders: map[string]string{"f1": "反垃圾"},
		Blueprints: map[string]SetBlueprint{
			MainKey: {Name: DefaultMainName, Graph: main},
			"k1":    {Name: "广告检测", Folder: "f1", Graph: sub},
		},
	}
}

func onMain(s Set, f func(*SetBlueprint)) Set { return edit(s, MainKey, f) }

func setConfig(id, config string) func(*SetBlueprint) {
	return func(b *SetBlueprint) { nodeAt(b, id).Config = json.RawMessage(config) }
}

func setPos(id string, x, y float64) func(*SetBlueprint) {
	return func(b *SetBlueprint) { nodeAt(b, id).Pos = [2]float64{x, y} }
}

// dropNode deletes node id and every edge from or to it, as the editor does.
func dropNode(id string) func(*SetBlueprint) {
	return func(b *SetBlueprint) {
		b.Graph.Nodes = slices.DeleteFunc(b.Graph.Nodes, func(n GraphNode) bool { return n.ID == id })
		b.Graph.Edges = slices.DeleteFunc(b.Graph.Edges, func(e Edge) bool { return e.From == id || e.To == id })
	}
}

func addNode(n GraphNode) func(*SetBlueprint) {
	return func(b *SetBlueprint) { b.Graph.Nodes = append(b.Graph.Nodes, n) }
}

func setEdge(from, port, to string) func(*SetBlueprint) {
	return func(b *SetBlueprint) {
		b.Graph.Edges = slices.DeleteFunc(b.Graph.Edges, func(e Edge) bool { return e.From == from && e.Port == port })
		b.Graph.Edges = append(b.Graph.Edges, Edge{From: from, Port: port, To: to})
	}
}

func both(fs ...func(*SetBlueprint)) func(*SetBlueprint) {
	return func(b *SetBlueprint) {
		for _, f := range fs {
			f(b)
		}
	}
}

func mergeWithSub(s Set, key string, b SetBlueprint) Set {
	out := cloneSet(s)
	out.Blueprints[key] = b
	return out
}

func mergeWithoutSub(s Set, key string) Set {
	out := cloneSet(s)
	delete(out.Blueprints, key)
	return out
}

// canonJSON re-encodes raw with sorted keys and no spacing; numbers stay as written. Absent config and
// an empty object are the same: neither has a config path.
func canonJSON(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("config %s: %v", raw, err)
	}
	return v
}

// canonSet is what a set holds, independent of node and edge order, JSON spacing and key order, and of
// which version rows it came from.
func canonSet(t *testing.T, s Set) string {
	t.Helper()
	type cnode struct {
		ID          string                 `json:"id"`
		Kind        string                 `json:"kind"`
		Ref         string                 `json:"ref"`
		Name        string                 `json:"name"`
		Description string                 `json:"description"`
		Pos         [2]float64             `json:"pos"`
		Config      any                    `json:"config"`
		Inputs      map[string]nodes.Input `json:"inputs"`
	}
	type cbp struct {
		Name   string  `json:"name"`
		Folder string  `json:"folder"`
		Schema int     `json:"schema"`
		Nodes  []cnode `json:"nodes"`
		Edges  []Edge  `json:"edges"`
	}
	out := struct {
		Folders    map[string]string `json:"folders"`
		Blueprints map[string]cbp    `json:"blueprints"`
	}{Folders: map[string]string{}, Blueprints: map[string]cbp{}}
	maps.Copy(out.Folders, s.Folders)
	for k, b := range s.Blueprints {
		c := cbp{Name: b.Name, Folder: b.Folder, Schema: b.Graph.Schema, Nodes: []cnode{}, Edges: slices.Clone(b.Graph.Edges)}
		for _, n := range b.Graph.Nodes {
			in := n.Inputs
			if len(in) == 0 {
				in = nil
			}
			c.Nodes = append(c.Nodes, cnode{n.ID, n.Kind, n.Ref, n.Name, n.Description, n.Pos, canonJSON(t, n.Config), in})
		}
		slices.SortFunc(c.Nodes, func(x, y cnode) int { return strings.Compare(x.ID, y.ID) })
		if c.Edges == nil {
			c.Edges = []Edge{}
		}
		slices.SortFunc(c.Edges, func(x, y Edge) int { return strings.Compare(x.From+"\x00"+x.Port, y.From+"\x00"+y.Port) })
		out.Blueprints[k] = c
	}
	b, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type conflictView struct {
	Path, Base, Theirs, Mine string
}

func rawView(t *testing.T, v json.RawMessage) string {
	t.Helper()
	if v == nil {
		return "<absent>"
	}
	b, err := json.Marshal(canonJSON(t, v))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func conflictViews(t *testing.T, cs []Conflict) []conflictView {
	t.Helper()
	out := []conflictView{}
	for _, c := range cs {
		out = append(out, conflictView{c.Path.String(), rawView(t, c.Base), rawView(t, c.Theirs), rawView(t, c.Mine)})
	}
	slices.SortFunc(out, func(x, y conflictView) int { return strings.Compare(x.Path, y.Path) })
	return out
}

// refRenames are the reference renames among rs; contracts/commits.md §3.4 lists them with kind "ref".
func refRenames(rs []Renamed) []renameView {
	out := []renameView{}
	for _, r := range rs {
		if r.Kind == "ref" {
			out = append(out, renameView{r.Blueprint, r.Kind, r.From, r.To})
		}
	}
	return out
}

// renameView is an entry of the 409 body's renamed list (blueprint, kind, from, to).
type renameView struct {
	Blueprint, Kind, From, To string
}

type mergeWant struct {
	set       Set
	conflicts []conflictView
	renamed   []renameView
}

func assertMerge(t *testing.T, b, h, m Set, want mergeWant) {
	t.Helper()
	got, cs, rs := Merge(b, h, m)
	if g, w := canonSet(t, got), canonSet(t, want.set); g != w {
		t.Errorf("merged set:\n got %s\nwant %s", g, w)
	}
	if want.conflicts == nil {
		want.conflicts = []conflictView{}
	}
	eqWS(t, "conflicts", conflictViews(t, cs), want.conflicts)
	if want.renamed == nil {
		want.renamed = []renameView{}
	}
	eqWS(t, "ref renames", refRenames(rs), want.renamed)
}

func mainPath(path string) string { return "blueprints/main/" + path }
func k1Path(path string) string   { return "blueprints/k1/" + path }

// ---- §3.3 structural cases ----

// C8: a node and an edge only one side added are taken, from either side.
func TestMergeTakesANodeOnlyOneSideAdded(t *testing.T) {
	b := mergeBase()
	added := onMain(b, both(addNode(gnode("s9", nodes.KindStop, "s1", 960, 320, "")), setEdge("sw1", "b2", "s9")))
	t.Run("theirs", func(t *testing.T) { assertMerge(t, b, added, b, mergeWant{set: added}) })
	t.Run("mine", func(t *testing.T) { assertMerge(t, b, b, added, mergeWant{set: added}) })
}

// C9: a node only one side deleted is deleted with its edges, while the other side's unrelated change stays.
func TestMergeDeletesANodeOnlyOneSideDeleted(t *testing.T) {
	b := mergeBase()
	h := onMain(b, dropNode("call1"))
	m := onMain(b, setConfig("c1", `{"expr":"evt.sender.is_bot"}`))
	assertMerge(t, b, h, m, mergeWant{set: onMain(b, both(dropNode("call1"), setConfig("c1", `{"expr":"evt.sender.is_bot"}`)))})
}

// C10: different config keys of one node, changed one on each side, are both taken.
func TestMergeTakesDifferentConfigKeysOfOneNode(t *testing.T) {
	b := mergeBase()
	withModel := strings.Replace(dConfig, `"preset_id":8`, `"preset_id":9`, 1)
	withBlocks := strings.Replace(dConfig, `"blocks":["text"]`, `"blocks":["text","image"]`, 1)
	h := onMain(b, setConfig("d1", withModel))
	m := onMain(b, setConfig("d1", withBlocks))
	assertMerge(t, b, h, m, mergeWant{set: onMain(b, setConfig("d1", strings.Replace(withModel, `"blocks":["text"]`, `"blocks":["text","image"]`, 1)))})
}

// C11: one config key changed to different values is a conflict with base / theirs / mine; the
// workspace holds mine there and everything else merged.
func TestMergeConflictsOnOneConfigKeyChangedDifferently(t *testing.T) {
	b := mergeBase()
	h := onMain(b, both(setConfig("c1", `{"expr":"evt.sender.is_bot"}`), setConfig("l5", `{"labels":["ham"]}`)))
	m := onMain(b, setConfig("c1", `{"expr":"evt.message.text == \"hi\""}`))
	assertMerge(t, b, h, m, mergeWant{
		set:       onMain(b, both(setConfig("c1", `{"expr":"evt.message.text == \"hi\""}`), setConfig("l5", `{"labels":["ham"]}`))),
		conflicts: []conflictView{{mainPath("nodes/c1/config/expr"), `"evt.sender.is_admin"`, `"evt.sender.is_bot"`, `"evt.message.text == \"hi\""`}},
	})
}

// The same change on both sides is no conflict ("两边一样取它").
func TestMergeTakesTheSameChangeMadeOnBothSides(t *testing.T) {
	b := mergeBase()
	h := onMain(b, both(setConfig("c1", `{"expr":"evt.sender.is_bot"}`), dropNode("l5")))
	m := onMain(b, both(setConfig("c1", `{ "expr": "evt.sender.is_bot" }`), dropNode("l5")))
	assertMerge(t, b, h, m, mergeWant{set: h})
}

// C12: one side deleted a node the other changed: a conflict, and the workspace keeps the copy that
// was not deleted, whichever side that is.
func TestMergeConflictsWhenOneSideDeletesANodeTheOtherChanged(t *testing.T) {
	b := mergeBase()
	deleted := onMain(b, dropNode("l5"))
	changed := onMain(b, setConfig("l5", `{"labels":["ham"]}`))
	t.Run("theirs deleted", func(t *testing.T) {
		assertMerge(t, b, deleted, changed, mergeWant{set: changed,
			conflicts: []conflictView{{mainPath("nodes/l5/config/labels"), `["spam"]`, "<absent>", `["ham"]`}}})
	})
	t.Run("mine deleted", func(t *testing.T) {
		assertMerge(t, b, changed, deleted, mergeWant{set: changed,
			conflicts: []conflictView{{mainPath("nodes/l5/config/labels"), `["spam"]`, `["ham"]`, "<absent>"}}})
	})
}

// C13: one execution output wired to different nodes on the two sides is a conflict; mine in the workspace.
func TestMergeConflictsOnOneOutputWiredDifferently(t *testing.T) {
	b := mergeBase()
	h := onMain(b, setEdge("sw1", "b2", "l5"))
	m := onMain(b, setEdge("sw1", "b2", "d1"))
	assertMerge(t, b, h, m, mergeWant{set: m, conflicts: []conflictView{{mainPath("edges/sw1/b2"), "<absent>", `"l5"`, `"d1"`}}})
}

// Outputs changed on different nodes are both taken; one side moving an edge is taken.
func TestMergeTakesEdgesChangedOnDifferentOutputs(t *testing.T) {
	b := mergeBase()
	h := onMain(b, setEdge("c1", "no", "l5"))
	m := onMain(b, setEdge("sw1", "b2", "d1"))
	assertMerge(t, b, h, m, mergeWant{set: onMain(b, both(setEdge("c1", "no", "l5"), setEdge("sw1", "b2", "d1")))})
}

// C20: they deleted a node, I wired a new edge to it: a conflict at my edge; the workspace keeps the
// node (the copy not deleted) and my edge.
func TestMergeConflictsWhenMyNewEdgeGoesToANodeTheyDeleted(t *testing.T) {
	b := mergeBase()
	h := onMain(b, dropNode("l5"))
	m := onMain(b, setEdge("sw1", "b2", "l5"))
	assertMerge(t, b, h, m, mergeWant{set: m, conflicts: []conflictView{{mainPath("edges/sw1/b2"), "<absent>", "<absent>", `"l5"`}}})
}

// C21: they deleted a sub blueprint (and the call to it), I added a node calling it: a conflict at
// the new node's callee; the workspace keeps the sub blueprint and my node, and their removed call.
func TestMergeConflictsWhenMyNewCallNamesASubBlueprintTheyDeleted(t *testing.T) {
	b := mergeBase()
	h := onMain(mergeWithoutSub(b, "k1"), dropNode("call1"))
	call2 := withInputs(gnode("call2", nodes.KindCallBlueprint, "call2", 720, 320, `{"blueprint":"k1"}`),
		map[string]nodes.Input{"i_target": {Ref: "evt.message"}})
	m := onMain(b, both(addNode(call2), setEdge("sw1", "b2", "call2")))
	assertMerge(t, b, h, m, mergeWant{
		set:       onMain(b, both(dropNode("call1"), addNode(call2), setEdge("sw1", "b2", "call2"))),
		conflicts: []conflictView{{mainPath("nodes/call2/config/blueprint"), "<absent>", "<absent>", `"k1"`}},
	})
}

// A sub blueprint one side deleted while the other changed it: a conflict at the changed path, and
// the workspace keeps the changed copy.
func TestMergeConflictsWhenOneSideDeletesABlueprintTheOtherChanged(t *testing.T) {
	b := mergeBase()
	deleted := onMain(mergeWithoutSub(b, "k1"), dropNode("call1"))
	changed := edit(b, "k1", setConfig("x1", `{"labels":["ad"]}`))
	keep := onMain(changed, dropNode("call1"))
	t.Run("theirs deleted", func(t *testing.T) {
		assertMerge(t, b, deleted, changed, mergeWant{set: keep,
			conflicts: []conflictView{{k1Path("nodes/x1/config/labels"), `["spam"]`, "<absent>", `["ad"]`}}})
	})
	t.Run("mine deleted", func(t *testing.T) {
		assertMerge(t, b, changed, deleted, mergeWant{set: keep,
			conflicts: []conflictView{{k1Path("nodes/x1/config/labels"), `["spam"]`, `["ad"]`, "<absent>"}}})
	})
}

// A blueprint one side deleted and the other left alone is deleted; both deleting it is no conflict.
func TestMergeDeletesABlueprintDeletedOnOneOrBothSides(t *testing.T) {
	b := mergeBase()
	deleted := onMain(mergeWithoutSub(b, "k1"), dropNode("call1"))
	t.Run("theirs only", func(t *testing.T) { assertMerge(t, b, deleted, b, mergeWant{set: deleted}) })
	t.Run("mine only", func(t *testing.T) { assertMerge(t, b, b, deleted, mergeWant{set: deleted}) })
	t.Run("both", func(t *testing.T) { assertMerge(t, b, deleted, deleted, mergeWant{set: deleted}) })
}

// ---- §3.2 lists kept by ID ----

func branchesWith(items ...string) string { return `{"branches":[` + strings.Join(items, ",") + `]}` }

const (
	brB1 = `{"id":"b1","name":"帮助","expr":"evt.message.text == \"/help\""}`
	brB2 = `{"id":"b2","name":"举报","expr":"true"}`
	brB3 = `{"id":"b3","name":"其他","expr":"evt.message.text == \"/x\""}`
)

// C14: branches added on both sides are all kept, in the order base's, theirs, mine.
func TestMergeKeepsBranchesAddedOnBothSidesInBaseTheirsMineOrder(t *testing.T) {
	b := mergeBase()
	his, mine := `{"id":"b4","name":"他的","expr":"false"}`, `{"id":"b5","name":"我的","expr":"false"}`
	h := onMain(b, setConfig("sw1", branchesWith(brB1, brB2, brB3, his)))
	m := onMain(b, setConfig("sw1", branchesWith(brB1, brB2, brB3, mine)))
	assertMerge(t, b, h, m, mergeWant{set: onMain(b, setConfig("sw1", branchesWith(brB1, brB2, brB3, his, mine)))})
}

// A branch added on one side and another branch edited on the other merge.
func TestMergeTakesABranchAddedAndAnotherEdited(t *testing.T) {
	b := mergeBase()
	added, edited := `{"id":"b4","name":"他的","expr":"false"}`, `{"id":"b2","name":"举报","expr":"evt.message.text == \"/report\""}`
	h := onMain(b, setConfig("sw1", branchesWith(brB1, brB2, brB3, added)))
	m := onMain(b, setConfig("sw1", branchesWith(brB1, edited, brB3)))
	assertMerge(t, b, h, m, mergeWant{set: onMain(b, setConfig("sw1", branchesWith(brB1, edited, brB3, added)))})
}

// One branch edited differently on both sides is a conflict on that branch alone; mine in the workspace.
func TestMergeConflictsOnOneBranchEditedDifferently(t *testing.T) {
	b := mergeBase()
	his, mine := `{"id":"b2","name":"举报","expr":"false"}`, `{"id":"b2","name":"投诉","expr":"true"}`
	h := onMain(b, setConfig("sw1", branchesWith(brB1, his, brB3)))
	m := onMain(b, setConfig("sw1", branchesWith(brB1, mine, brB3)))
	assertMerge(t, b, h, m, mergeWant{
		set: m,
		conflicts: []conflictView{{mainPath("nodes/sw1/config/branches/b2"),
			`{"expr":"true","id":"b2","name":"举报"}`, `{"expr":"false","id":"b2","name":"举报"}`, `{"expr":"true","id":"b2","name":"投诉"}`}},
	})
}

// C15: both sides reordered the branches differently: a conflict on the order; mine in the workspace.
func TestMergeConflictsWhenBothSidesReorderBranches(t *testing.T) {
	b := mergeBase()
	h := onMain(b, setConfig("sw1", branchesWith(brB2, brB1, brB3)))
	m := onMain(b, setConfig("sw1", branchesWith(brB1, brB3, brB2)))
	assertMerge(t, b, h, m, mergeWant{
		set:       m,
		conflicts: []conflictView{{mainPath("nodes/sw1/config/branches"), `["b1","b2","b3"]`, `["b2","b1","b3"]`, `["b1","b3","b2"]`}},
	})
}

// Only one side reordered ("只有一边调过就用它的"); the other side's new branch goes after the reordered ones.
func TestMergeTakesTheOrderOnlyOneSideChanged(t *testing.T) {
	b := mergeBase()
	added := `{"id":"b4","name":"我的","expr":"false"}`
	h := onMain(b, setConfig("sw1", branchesWith(brB2, brB1, brB3)))
	m := onMain(b, setConfig("sw1", branchesWith(brB1, brB2, brB3, added)))
	assertMerge(t, b, h, m, mergeWant{set: onMain(b, setConfig("sw1", branchesWith(brB2, brB1, brB3, added)))})
}

func startWith(inputs ...string) string {
	return `{"event":"message","enrich":{},"inputs":[` + strings.Join(inputs, ",") + `]}`
}

const (
	inTarget = `{"id":"i_target","name":"目标","type":"message","required":true,"help":""}`
	inKw     = `{"id":"i_kw","name":"关键词","type":"text","required":false,"help":"","default":"x"}`
)

// The start node's plain inputs merge by ID: one added on one side, another edited on the other.
func TestMergeTakesAStartInputAddedAndAnotherEdited(t *testing.T) {
	b := mergeBase()
	added := `{"id":"i_n","name":"次数","type":"number","required":false,"help":""}`
	edited := `{"id":"i_kw","name":"关键词","type":"text","required":false,"help":"","default":"y"}`
	h := edit(b, "k1", setConfig("st", startWith(inTarget, inKw, added)))
	m := edit(b, "k1", setConfig("st", startWith(inTarget, edited)))
	assertMerge(t, b, h, m, mergeWant{set: edit(b, "k1", setConfig("st", startWith(inTarget, edited, added)))})
}

func TestMergeConflictsOnOneStartInputEditedDifferently(t *testing.T) {
	b := mergeBase()
	his := `{"id":"i_kw","name":"关键词","type":"text","required":true,"help":""}`
	mine := `{"id":"i_kw","name":"关键字","type":"text","required":false,"help":"","default":"x"}`
	h := edit(b, "k1", setConfig("st", startWith(inTarget, his)))
	m := edit(b, "k1", setConfig("st", startWith(inTarget, mine)))
	assertMerge(t, b, h, m, mergeWant{
		set: m,
		conflicts: []conflictView{{k1Path("nodes/st/config/inputs/i_kw"),
			`{"default":"x","help":"","id":"i_kw","name":"关键词","required":false,"type":"text"}`,
			`{"help":"","id":"i_kw","name":"关键词","required":true,"type":"text"}`,
			`{"default":"x","help":"","id":"i_kw","name":"关键字","required":false,"type":"text"}`}},
	})
}

func decisionWith(questions ...string) string {
	return `{"questions":[` + strings.Join(questions, ",") + `],"model":{"preset_id":8},"llm_upstream":{"id":7,"kind":"platform"},"blocks":["text"]}`
}

const (
	qAd    = `{"name":"ad","type":"yes_no","instructions":"是广告吗","options":[]}`
	qPrice = `{"name":"price","type":"yes_no","instructions":"在问价吗","options":[]}`
)

// The decision's questions merge by name: one added on one side, another edited on the other.
func TestMergeTakesAQuestionAddedAndAnotherEdited(t *testing.T) {
	b := mergeBase()
	added := `{"name":"spam","type":"yes_no","instructions":"在刷屏吗","options":[]}`
	edited := `{"name":"price","type":"yes_no","instructions":"在问价格吗","options":[]}`
	h := onMain(b, setConfig("d1", decisionWith(qAd, qPrice, added)))
	m := onMain(b, setConfig("d1", decisionWith(qAd, edited)))
	assertMerge(t, b, h, m, mergeWant{set: onMain(b, setConfig("d1", decisionWith(qAd, edited, added)))})
}

func TestMergeConflictsOnOneQuestionEditedDifferently(t *testing.T) {
	b := mergeBase()
	his := `{"name":"ad","type":"yes_no","instructions":"是不是广告","options":[]}`
	mine := `{"name":"ad","type":"yes_no","instructions":"是推广吗","options":[]}`
	h := onMain(b, setConfig("d1", decisionWith(his, qPrice)))
	m := onMain(b, setConfig("d1", decisionWith(mine, qPrice)))
	assertMerge(t, b, h, m, mergeWant{
		set: m,
		conflicts: []conflictView{{mainPath("nodes/d1/config/questions/ad"),
			`{"instructions":"是广告吗","name":"ad","options":[],"type":"yes_no"}`,
			`{"instructions":"是不是广告","name":"ad","options":[],"type":"yes_no"}`,
			`{"instructions":"是推广吗","name":"ad","options":[],"type":"yes_no"}`}},
	})
}

// ---- positions ----

// C19: a node moved differently on both sides takes my position, with no conflict; a move only they
// made is a change on one side and is taken.
func TestMergePositions(t *testing.T) {
	b := mergeBase()
	t.Run("both moved", func(t *testing.T) {
		assertMerge(t, b, onMain(b, setPos("c1", 300, 40)), onMain(b, setPos("c1", 500, 80)), mergeWant{set: onMain(b, setPos("c1", 500, 80))})
	})
	t.Run("only theirs moved", func(t *testing.T) {
		h := onMain(b, setPos("c1", 300, 40))
		assertMerge(t, b, h, b, mergeWant{set: h})
	})
	t.Run("only mine moved, theirs changed its config", func(t *testing.T) {
		h := onMain(b, setConfig("c1", `{"expr":"evt.sender.is_bot"}`))
		m := onMain(b, setPos("c1", 500, 80))
		assertMerge(t, b, h, m, mergeWant{set: onMain(b, both(setConfig("c1", `{"expr":"evt.sender.is_bot"}`), setPos("c1", 500, 80)))})
	})
}

// ---- blueprints and folders ----

// A rename on one side and a folder move on the other are both taken; renames that differ conflict.
func TestMergeBlueprintNameAndFolder(t *testing.T) {
	b := mergeBase()
	rename := func(name string) func(*SetBlueprint) { return func(x *SetBlueprint) { x.Name = name } }
	t.Run("rename and move", func(t *testing.T) {
		h := edit(b, "k1", rename("广告识别"))
		m := edit(b, "k1", func(x *SetBlueprint) { x.Folder = "" })
		assertMerge(t, b, h, m, mergeWant{set: edit(b, "k1", func(x *SetBlueprint) { x.Name, x.Folder = "广告识别", "" })})
	})
	t.Run("renamed differently", func(t *testing.T) {
		h := edit(b, "k1", rename("广告识别"))
		m := edit(b, "k1", rename("广告过滤"))
		assertMerge(t, b, h, m, mergeWant{set: m, conflicts: []conflictView{{k1Path("name"), `"广告检测"`, `"广告识别"`, `"广告过滤"`}}})
	})
}

func mergeFolders(s Set, folders map[string]string) Set {
	out := cloneSet(s)
	out.Folders = folders
	return out
}

// Folders added on each side are all kept; one folder renamed differently on both sides is a conflict.
func TestMergeFolders(t *testing.T) {
	b := mergeBase()
	t.Run("added on each side", func(t *testing.T) {
		h := mergeFolders(b, map[string]string{"f1": "反垃圾", "f2": "迎新"})
		m := mergeFolders(b, map[string]string{"f1": "反垃圾", "f3": "统计"})
		assertMerge(t, b, h, m, mergeWant{set: mergeFolders(b, map[string]string{"f1": "反垃圾", "f2": "迎新", "f3": "统计"})})
	})
	t.Run("renamed differently", func(t *testing.T) {
		h := mergeFolders(b, map[string]string{"f1": "反广告"})
		m := mergeFolders(b, map[string]string{"f1": "清理"})
		assertMerge(t, b, h, m, mergeWant{set: m, conflicts: []conflictView{{"folders/f1/name", `"反垃圾"`, `"反广告"`, `"清理"`}}})
	})
}

// ---- §3.1 tidying mine ----

func mergeNewSub(name string) SetBlueprint {
	return SetBlueprint{Name: name, Graph: graphOf([]GraphNode{gnode("st", nodes.KindStart, "", 0, 0, `{"event":"member_join","enrich":{},"inputs":[]}`)})}
}

// C16: sub blueprints new on both sides with one name are no conflict; mine is renamed "name(2)",
// "(3)" when "(2)" is taken, and a name too long for the suffix within 32 characters loses its end.
func TestMergeRenamesMyNewSubBlueprintThatTakesTheirNewName(t *testing.T) {
	b := mergeBase()
	t.Run("(2)", func(t *testing.T) {
		h := mergeWithSub(b, "kh1", mergeNewSub("欢迎"))
		m := mergeWithSub(b, "km1", mergeNewSub("欢迎"))
		assertMerge(t, b, h, m, mergeWant{set: mergeWithSub(h, "km1", mergeNewSub("欢迎(2)"))})
	})
	t.Run("(2) taken", func(t *testing.T) {
		h := mergeWithSub(mergeWithSub(b, "kh1", mergeNewSub("欢迎")), "kh2", mergeNewSub("欢迎(2)"))
		m := mergeWithSub(b, "km1", mergeNewSub("欢迎"))
		assertMerge(t, b, h, m, mergeWant{set: mergeWithSub(h, "km1", mergeNewSub("欢迎(3)"))})
	})
	t.Run("32 characters", func(t *testing.T) {
		long := strings.Repeat("长", 31) + "名"
		if utf8.RuneCountInString(long) != 32 {
			t.Fatal("fixture name is not 32 characters")
		}
		h := mergeWithSub(b, "kh1", mergeNewSub(long))
		m := mergeWithSub(b, "km1", mergeNewSub(long))
		assertMerge(t, b, h, m, mergeWant{set: mergeWithSub(h, "km1", mergeNewSub(strings.Repeat("长", 29)+"(2)"))})
	})
}

// C17: both sides added a node with reference name d2; mine becomes the kind's next free number d3,
// and my expressions reading d2 read d3, leaving the string constant "d2" and d20 alone.
func TestMergeRenumbersMyNewNodeThatTakesTheirNewRef(t *testing.T) {
	b := mergeBase()
	their := gnode("dh", nodes.KindDecision, "d2", 480, 320, decisionWith(qAd))
	their.Name = "他的判断"
	mine := gnode("dm", nodes.KindDecision, "d2", 480, 480, decisionWith(qPrice))
	mine.Name = "我的判断"
	cond := gnode("cm", nodes.KindCondition, "c2", 720, 480, `{"expr":"d2.price == \"d2\" && d20.ok"}`)
	h := onMain(b, both(addNode(their), setEdge("sw1", "b2", "dh")))
	m := onMain(b, both(addNode(mine), addNode(cond), setEdge("c1", "no", "dm"), setEdge("dm", "out", "cm")))

	mine.Ref = "d3"
	cond.Config = json.RawMessage(`{"expr":"d3.price == \"d2\" && d20.ok"}`)
	assertMerge(t, b, h, m, mergeWant{
		set:     onMain(b, both(addNode(their), setEdge("sw1", "b2", "dh"), addNode(mine), addNode(cond), setEdge("c1", "no", "dm"), setEdge("dm", "out", "cm"))),
		renamed: []renameView{{MainKey, "ref", "d2", "d3"}},
	})
}

// A new ref that does not collide is left as it is, even when the other side added a node of the kind.
func TestMergeKeepsMyNewRefWhenNothingCollides(t *testing.T) {
	b := mergeBase()
	h := onMain(b, addNode(gnode("dh", nodes.KindDecision, "d2", 480, 320, decisionWith(qAd))))
	m := onMain(b, addNode(gnode("dm", nodes.KindDecision, "d3", 480, 480, decisionWith(qPrice))))
	assertMerge(t, b, h, m, mergeWant{set: onMain(h, addNode(gnode("dm", nodes.KindDecision, "d3", 480, 480, decisionWith(qPrice))))})
}

// C18: both sides added a node with one ID; mine takes a new random 6-character ID that no node of the
// blueprint has, and my edges follow it.
func TestMergeGivesMyNewNodeANewIDWhenTheirsTookIt(t *testing.T) {
	b := mergeBase()
	h := onMain(b, both(addNode(gnode("n7", nodes.KindStop, "s1", 960, 320, "")), setEdge("c1", "no", "n7")))
	m := onMain(b, both(addNode(gnode("n7", nodes.KindAddLabels, "l6", 960, 480, `{"labels":["mine"]}`)), setEdge("sw1", "b2", "n7")))

	got, cs, rs := Merge(b, h, m)
	var newID string
	ids := map[string]int{}
	for _, n := range got.Blueprints[MainKey].Graph.Nodes {
		ids[n.ID]++
		if n.Ref == "l6" {
			newID = n.ID
		}
	}
	if len(newID) != 6 || newID == "n7" || ids[newID] != 1 || ids["n7"] != 1 {
		t.Fatalf("my node's ID = %q (node IDs %v); want a new 6-character ID no other node has", newID, ids)
	}
	want := onMain(h, both(addNode(gnode(newID, nodes.KindAddLabels, "l6", 960, 480, `{"labels":["mine"]}`)), setEdge("sw1", "b2", newID)))
	if g, w := canonSet(t, got), canonSet(t, want); g != w {
		t.Errorf("merged set:\n got %s\nwant %s", g, w)
	}
	eqWS(t, "conflicts", conflictViews(t, cs), []conflictView{})
	eqWS(t, "ref renames", refRenames(rs), []renameView{})
}

// ---- values ----

// "两边一样取它" is about the value: 9 and 9.0 are one number, so writing it either way on the two sides
// is no conflict (impl-notes US4: the path canonical form keeps them apart; US5 reading).
func TestMergeTakesOneNumberWrittenTwoWays(t *testing.T) {
	b := mergeBase()
	h := onMain(b, setConfig("d1", strings.Replace(dConfig, `"preset_id":8`, `"preset_id":9`, 1)))
	m := onMain(b, setConfig("d1", strings.Replace(dConfig, `"preset_id":8`, `"preset_id":9.0`, 1)))
	_, cs, _ := Merge(b, h, m)
	eqWS(t, "conflicts", conflictViews(t, cs), []conflictView{})
}

// Nothing changed on either side gives the base back, with no conflict.
func TestMergeOfThreeEqualSetsIsTheBase(t *testing.T) {
	b := mergeBase()
	assertMerge(t, b, mergeBase(), mergeBase(), mergeWant{set: b})
}
