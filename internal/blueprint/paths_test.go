package blueprint

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/nodes"
)

// The paths of contracts/commits.md §3.2 are what the diff and the three-way merge compare, so their
// exact set and values are pinned here with literals.

type pathRow struct {
	Path     string
	Value    string
	Position bool
	Order    bool
}

// pathRows is Paths(s) in SortedPaths order.
func pathRows(s Set) []pathRow {
	m := Paths(s)
	out := []pathRow{}
	for _, p := range SortedPaths(m) {
		v := m[p]
		out = append(out, pathRow{p.String(), string(v.Value), v.Position, v.Order})
	}
	return out
}

func eqRows(t *testing.T, what string, got, want []pathRow) {
	t.Helper()
	if reflect.DeepEqual(got, want) {
		return
	}
	n := max(len(got), len(want))
	for i := range n {
		var g, w pathRow
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("%s row %d:\n got %+v\nwant %+v", what, i, g, w)
		}
	}
	t.FailNow()
}

func gnode(id, kind, ref string, x, y float64, config string) GraphNode {
	n := GraphNode{ID: id, Kind: kind, Ref: ref, Name: ref, Pos: [2]float64{x, y}}
	if config != "" {
		n.Config = json.RawMessage(config)
	}
	return n
}

func withInputs(n GraphNode, in map[string]nodes.Input) GraphNode { n.Inputs = in; return n }

func graphOf(ns []GraphNode, es ...Edge) Graph {
	if es == nil {
		es = []Edge{}
	}
	return Graph{Schema: GraphSchemaVersion, Nodes: ns, Edges: es}
}

// sampleSet is a main blueprint with an event source, a condition, a decision, a switch and a call
// node, a sub blueprint with a start node and one more node in folder f1, and the folder.
func sampleSet() Set {
	cond := gnode("c1", nodes.KindCondition, "c1", 240, 0, `{"expr":"evt.sender.is_admin"}`)
	cond.Name, cond.Description = "是管理员", "看发送者"
	decision := withInputs(gnode("d1", nodes.KindDecision, "d1", 480, 0,
		`{"questions":[{"name":"ad","type":"yes_no","instructions":"是广告吗","options":[]},{"type":"yes_no","name":"price","options":[],"instructions":"在问价吗"}],
		  "model":{"preset_id":8},"llm_upstream":{"id":7,"kind":"platform"},"blocks":["text"]}`),
		map[string]nodes.Input{"material": {Ref: "evt.message"}})
	sw := gnode("sw1", nodes.KindSwitch, "sw1", 480, 160,
		`{"branches":[{"id":"b1","name":"帮助","expr":"evt.message.text == \"/help\""},{"id":"b2","name":"举报","expr":"true"}]}`)
	call := withInputs(gnode("call1", nodes.KindCallBlueprint, "call1", 720, 0, `{"blueprint":"k1"}`),
		map[string]nodes.Input{"i_target": {Ref: "evt.message"}, "i_kw": {Const: json.RawMessage(`"价格"`)}})
	main := graphOf([]GraphNode{gnode("message", nodes.KindEventSource, "", 0, 0, `{"enrich":{"references":false}}`), cond, decision, sw, call},
		Edge{From: "message", Port: "out", To: "c1"}, Edge{From: "c1", Port: "yes", To: "d1"}, Edge{From: "c1", Port: "no", To: "sw1"},
		Edge{From: "d1", Port: "out", To: "call1"}, Edge{From: "sw1", Port: "b1", To: "call1"})

	start := gnode("st", nodes.KindStart, "", 0, 0, `{"event":"message","enrich":{},"inputs":[
		{"id":"i_target","name":"目标","type":"message","required":true,"help":""},
		{"id":"i_kw","name":"关键词","type":"text","required":false,"help":"","default":"x"}]}`)
	sub := graphOf([]GraphNode{start, gnode("x1", nodes.KindAddLabels, "x1", 240, 0, `{"labels":["spam"]}`)},
		Edge{From: "st", Port: "out", To: "x1"})

	return Set{
		Folders: map[string]string{"f1": "反垃圾"},
		Blueprints: map[string]SetBlueprint{
			MainKey: {Name: "主蓝图", Graph: main},
			"k1":    {Name: "广告检测", Folder: "f1", Graph: sub},
		},
	}
}

func TestPathsOfASetListEveryPathInStringOrder(t *testing.T) {
	eqRows(t, "paths", pathRows(sampleSet()), []pathRow{
		{"blueprints/k1/edges/st/out", `"x1"`, false, false},
		{"blueprints/k1/folder", `"f1"`, false, false},
		{"blueprints/k1/name", `"广告检测"`, false, false},
		{"blueprints/k1/nodes/st/config/enrich", `{}`, false, false},
		{"blueprints/k1/nodes/st/config/event", `"message"`, false, false},
		{"blueprints/k1/nodes/st/config/inputs", `["i_target","i_kw"]`, false, true},
		{"blueprints/k1/nodes/st/config/inputs/i_kw", `{"default":"x","help":"","id":"i_kw","name":"关键词","required":false,"type":"text"}`, false, false},
		{"blueprints/k1/nodes/st/config/inputs/i_target", `{"help":"","id":"i_target","name":"目标","required":true,"type":"message"}`, false, false},
		{"blueprints/k1/nodes/st/kind", `"start"`, false, false},
		{"blueprints/k1/nodes/st/pos", `[0,0]`, true, false},
		{"blueprints/k1/nodes/x1/config/labels", `["spam"]`, false, false},
		{"blueprints/k1/nodes/x1/kind", `"add_labels"`, false, false},
		{"blueprints/k1/nodes/x1/name", `"x1"`, false, false},
		{"blueprints/k1/nodes/x1/pos", `[240,0]`, true, false},
		{"blueprints/k1/nodes/x1/ref", `"x1"`, false, false},

		{"blueprints/main/edges/c1/no", `"sw1"`, false, false},
		{"blueprints/main/edges/c1/yes", `"d1"`, false, false},
		{"blueprints/main/edges/d1/out", `"call1"`, false, false},
		{"blueprints/main/edges/message/out", `"c1"`, false, false},
		{"blueprints/main/edges/sw1/b1", `"call1"`, false, false},
		{"blueprints/main/name", `"主蓝图"`, false, false},

		{"blueprints/main/nodes/c1/config/expr", `"evt.sender.is_admin"`, false, false},
		{"blueprints/main/nodes/c1/description", `"看发送者"`, false, false},
		{"blueprints/main/nodes/c1/kind", `"condition"`, false, false},
		{"blueprints/main/nodes/c1/name", `"是管理员"`, false, false},
		{"blueprints/main/nodes/c1/pos", `[240,0]`, true, false},
		{"blueprints/main/nodes/c1/ref", `"c1"`, false, false},

		{"blueprints/main/nodes/call1/config/blueprint", `"k1"`, false, false},
		{"blueprints/main/nodes/call1/inputs/i_kw", `{"const":"价格"}`, false, false},
		{"blueprints/main/nodes/call1/inputs/i_target", `{"ref":"evt.message"}`, false, false},
		{"blueprints/main/nodes/call1/kind", `"call_blueprint"`, false, false},
		{"blueprints/main/nodes/call1/name", `"call1"`, false, false},
		{"blueprints/main/nodes/call1/pos", `[720,0]`, true, false},
		{"blueprints/main/nodes/call1/ref", `"call1"`, false, false},

		{"blueprints/main/nodes/d1/config/blocks", `["text"]`, false, false},
		{"blueprints/main/nodes/d1/config/llm_upstream", `{"id":7,"kind":"platform"}`, false, false},
		{"blueprints/main/nodes/d1/config/model", `{"preset_id":8}`, false, false},
		{"blueprints/main/nodes/d1/config/questions", `["ad","price"]`, false, true},
		{"blueprints/main/nodes/d1/config/questions/ad", `{"instructions":"是广告吗","name":"ad","options":[],"type":"yes_no"}`, false, false},
		{"blueprints/main/nodes/d1/config/questions/price", `{"instructions":"在问价吗","name":"price","options":[],"type":"yes_no"}`, false, false},
		{"blueprints/main/nodes/d1/inputs/material", `{"ref":"evt.message"}`, false, false},
		{"blueprints/main/nodes/d1/kind", `"decision"`, false, false},
		{"blueprints/main/nodes/d1/name", `"d1"`, false, false},
		{"blueprints/main/nodes/d1/pos", `[480,0]`, true, false},
		{"blueprints/main/nodes/d1/ref", `"d1"`, false, false},

		{"blueprints/main/nodes/message/config/enrich", `{"references":false}`, false, false},
		{"blueprints/main/nodes/message/kind", `"event_source"`, false, false},
		{"blueprints/main/nodes/message/pos", `[0,0]`, true, false},

		{"blueprints/main/nodes/sw1/config/branches", `["b1","b2"]`, false, true},
		{"blueprints/main/nodes/sw1/config/branches/b1", `{"expr":"evt.message.text == \"/help\"","id":"b1","name":"帮助"}`, false, false},
		{"blueprints/main/nodes/sw1/config/branches/b2", `{"expr":"true","id":"b2","name":"举报"}`, false, false},
		{"blueprints/main/nodes/sw1/kind", `"switch"`, false, false},
		{"blueprints/main/nodes/sw1/name", `"sw1"`, false, false},
		{"blueprints/main/nodes/sw1/pos", `[480,160]`, true, false},
		{"blueprints/main/nodes/sw1/ref", `"sw1"`, false, false},

		{"folders/f1/name", `"反垃圾"`, false, false},
	})
}

func onlyNode(kind, config string) Set {
	return Set{Folders: map[string]string{}, Blueprints: map[string]SetBlueprint{
		MainKey: {Name: "主蓝图", Graph: graphOf([]GraphNode{gnode("n1", kind, "", 0, 0, config)})},
	}}
}

// configRows are the config paths of the only node of onlyNode.
func configRows(s Set) []pathRow {
	out := []pathRow{}
	for _, r := range pathRows(s) {
		const prefix = "blueprints/main/nodes/n1/config"
		if len(r.Path) >= len(prefix) && r.Path[:len(prefix)] == prefix {
			out = append(out, r)
		}
	}
	return out
}

// A list kept by ID only splits into items when every item has a usable, unique ID; otherwise the
// whole list is one path, like any other list. Only the three listed kind/field pairs split.
func TestPathsOfAListByIDFallBackToTheWholeList(t *testing.T) {
	for _, c := range []struct {
		name   string
		kind   string
		config string
		want   []pathRow
	}{
		{"item without an ID", nodes.KindSwitch, `{"branches":[{"id":"b1","expr":"true"},{"expr":"false"}]}`,
			[]pathRow{{"blueprints/main/nodes/n1/config/branches", `[{"expr":"true","id":"b1"},{"expr":"false"}]`, false, false}}},
		{"empty ID", nodes.KindSwitch, `{"branches":[{"id":"","expr":"true"}]}`,
			[]pathRow{{"blueprints/main/nodes/n1/config/branches", `[{"expr":"true","id":""}]`, false, false}}},
		{"ID that is not a string", nodes.KindSwitch, `{"branches":[{"id":1,"expr":"true"}]}`,
			[]pathRow{{"blueprints/main/nodes/n1/config/branches", `[{"expr":"true","id":1}]`, false, false}}},
		{"duplicate IDs", nodes.KindStart, `{"inputs":[{"id":"i_a","name":"a"},{"id":"i_a","name":"b"}]}`,
			[]pathRow{{"blueprints/main/nodes/n1/config/inputs", `[{"id":"i_a","name":"a"},{"id":"i_a","name":"b"}]`, false, false}}},
		{"ID with a slash", nodes.KindDecision, `{"questions":[{"name":"a/b"}]}`,
			[]pathRow{{"blueprints/main/nodes/n1/config/questions", `[{"name":"a/b"}]`, false, false}}},
		{"items that are not objects", nodes.KindSwitch, `{"branches":["b1","b2"]}`,
			[]pathRow{{"blueprints/main/nodes/n1/config/branches", `["b1","b2"]`, false, false}}},
		{"not a list", nodes.KindSwitch, `{"branches":{"id":"b1"}}`,
			[]pathRow{{"blueprints/main/nodes/n1/config/branches", `{"id":"b1"}`, false, false}}},
		{"empty list", nodes.KindSwitch, `{"branches":[]}`,
			[]pathRow{{"blueprints/main/nodes/n1/config/branches", `[]`, false, true}}},
		{"listed field of another kind", nodes.KindCondition, `{"branches":[{"id":"b1"}]}`,
			[]pathRow{{"blueprints/main/nodes/n1/config/branches", `[{"id":"b1"}]`, false, false}}},
		{"decision questions are keyed by name, not id", nodes.KindDecision, `{"questions":[{"id":"q1","name":"ad"}]}`,
			[]pathRow{
				{"blueprints/main/nodes/n1/config/questions", `["ad"]`, false, true},
				{"blueprints/main/nodes/n1/config/questions/ad", `{"id":"q1","name":"ad"}`, false, false},
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			eqRows(t, "config paths", configRows(onlyNode(c.kind, c.config)), c.want)
		})
	}
}

// A config that is not a JSON object is kept whole under "config"; a node without config has no
// config path at all.
func TestPathsOfAConfigThatIsNotAnObject(t *testing.T) {
	for _, c := range []struct {
		name   string
		config string
		want   []pathRow
	}{
		{"array", `[1, 2]`, []pathRow{{"blueprints/main/nodes/n1/config", `[1,2]`, false, false}}},
		{"string", `"x"`, []pathRow{{"blueprints/main/nodes/n1/config", `"x"`, false, false}}},
		{"null", `null`, []pathRow{{"blueprints/main/nodes/n1/config", `null`, false, false}}},
		{"empty object", `{}`, []pathRow{}},
		{"absent", ``, []pathRow{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			eqRows(t, "config paths", configRows(onlyNode(nodes.KindCondition, c.config)), c.want)
		})
	}
}

// Values are canonical JSON: the same config written with other key order or spacing has the same
// paths and byte-equal values, so it is not a change.
func TestPathsValuesAreCanonical(t *testing.T) {
	a := onlyNode(nodes.KindDecision, `{"questions":[{"name":"ad","type":"yes_no","options":[]}],"llm_upstream":{"kind":"platform","id":7}}`)
	b := onlyNode(nodes.KindDecision, "{ \"llm_upstream\" : { \"id\" : 7, \"kind\" : \"platform\" },\n \"questions\" : [ { \"options\" : [ ], \"type\" : \"yes_no\", \"name\" : \"ad\" } ] }")
	if pa, pb := Paths(a), Paths(b); !reflect.DeepEqual(pa, pb) {
		t.Fatalf("paths differ:\n a %v\n b %v", pathRows(a), pathRows(b))
	}
	eqRows(t, "config paths", configRows(a), []pathRow{
		{"blueprints/main/nodes/n1/config/llm_upstream", `{"id":7,"kind":"platform"}`, false, false},
		{"blueprints/main/nodes/n1/config/questions", `["ad"]`, false, true},
		{"blueprints/main/nodes/n1/config/questions/ad", `{"name":"ad","options":[],"type":"yes_no"}`, false, false},
	})
	// Numbers keep the digits they were written with: a large ID must not round through float64.
	eqRows(t, "large number", configRows(onlyNode(nodes.KindCondition, `{"id":9007199254740993}`)),
		[]pathRow{{"blueprints/main/nodes/n1/config/id", `9007199254740993`, false, false}})
}

// A blueprint outside any folder has no folder path; a node without a ref, name or description has
// no path for them; a set without folders has no folder paths.
func TestPathsLeaveOutEmptyFields(t *testing.T) {
	s := Set{Blueprints: map[string]SetBlueprint{MainKey: {Name: "主蓝图", Graph: graphOf([]GraphNode{gnode("n1", nodes.KindStop, "", 1.5, -2, "")})}}}
	eqRows(t, "paths", pathRows(s), []pathRow{
		{"blueprints/main/name", `"主蓝图"`, false, false},
		{"blueprints/main/nodes/n1/kind", `"stop"`, false, false},
		{"blueprints/main/nodes/n1/pos", `[1.5,-2]`, true, false},
	})
}

func TestPathStringAndExistencePath(t *testing.T) {
	for _, c := range []struct {
		path      Path
		str       string
		existence string
	}{
		{Path{Folder: "f1", Field: FieldName}, "folders/f1/name", "folders/f1/name"},
		{Path{Blueprint: "k1", Field: FieldName}, "blueprints/k1/name", "blueprints/k1/name"},
		{Path{Blueprint: "k1", Field: FieldFolder}, "blueprints/k1/folder", "blueprints/k1/name"},
		{Path{Blueprint: "main", Node: "d1", Field: FieldKind}, "blueprints/main/nodes/d1/kind", "blueprints/main/nodes/d1/kind"},
		{Path{Blueprint: "main", Node: "d1", Field: "config/questions/ad"}, "blueprints/main/nodes/d1/config/questions/ad", "blueprints/main/nodes/d1/kind"},
		{Path{Blueprint: "main", Node: "d1", Field: "inputs/material"}, "blueprints/main/nodes/d1/inputs/material", "blueprints/main/nodes/d1/kind"},
		{Path{Blueprint: "main", Node: "c1", Port: "yes"}, "blueprints/main/edges/c1/yes", "blueprints/main/nodes/c1/kind"},
	} {
		t.Run(c.str, func(t *testing.T) {
			if got := c.path.String(); got != c.str {
				t.Errorf("String() = %q, want %q", got, c.str)
			}
			if got := c.path.ExistencePath().String(); got != c.existence {
				t.Errorf("ExistencePath() = %q, want %q", got, c.existence)
			}
		})
	}
}

func TestSortedPathsOrdersByString(t *testing.T) {
	m := map[Path]PathValue{
		{Folder: "f1", Field: FieldName}:                    {},
		{Blueprint: "main", Node: "c1", Field: FieldKind}:   {},
		{Blueprint: "main", Node: "call1", Field: FieldPos}: {},
		{Blueprint: "main", Node: "c1", Port: "yes"}:        {},
		{Blueprint: "main", Field: FieldName}:               {},
		{Blueprint: "k1", Field: FieldName}:                 {},
		{Blueprint: "main", Node: "c1", Field: "config/a"}:  {},
		{Blueprint: "main", Node: "c1", Field: "config"}:    {},
	}
	got := []string{}
	for _, p := range SortedPaths(m) {
		got = append(got, p.String())
	}
	want := []string{
		"blueprints/k1/name",
		"blueprints/main/edges/c1/yes",
		"blueprints/main/name",
		"blueprints/main/nodes/c1/config",
		"blueprints/main/nodes/c1/config/a",
		"blueprints/main/nodes/c1/kind",
		"blueprints/main/nodes/call1/pos",
		"folders/f1/name",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SortedPaths:\n got %q\nwant %q", got, want)
	}
}
