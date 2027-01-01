package blueprint

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/grants"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

// The check's result shape is reached only through the helpers below
// (validateSet, issuesOf, errorsOf, issuesWithCode, keysWithIssues), so a
// change to Result, ValidateOptions or the issue types touches only them.

type issue struct {
	Sev  string
	Loc  string
	Code string
}

const (
	sevError   = "error"
	sevWarning = "warning"
)

func validateSet(s Set) Result {
	return ValidateSet(context.Background(), s, ValidateOptions{})
}

func sortIssues(is []issue) []issue {
	slices.SortFunc(is, func(a, b issue) int {
		if c := strings.Compare(a.Loc, b.Loc); c != 0 {
			return c
		}
		return strings.Compare(a.Code, b.Code)
	})
	return is
}

func errorsOf(res Result, key string) []issue {
	out := []issue{}
	for _, e := range res.Blueprints[key].Errors {
		out = append(out, issue{sevError, e.Field, e.Code})
	}
	return sortIssues(out)
}

func warningsOf(res Result, key string) []issue {
	out := []issue{}
	for _, w := range res.Blueprints[key].Warnings {
		out = append(out, issue{sevWarning, w.Location, w.Code})
	}
	return sortIssues(out)
}

// issuesOf is every issue of one blueprint: errors first, then warnings.
func issuesOf(res Result, key string) []issue {
	return append(errorsOf(res, key), warningsOf(res, key)...)
}

func issuesWithCode(res Result, key, code string) []issue {
	out := []issue{}
	for _, is := range issuesOf(res, key) {
		if is.Code == code {
			out = append(out, is)
		}
	}
	return out
}

func keysWithIssues(res Result) []string {
	out := []string{}
	for k, r := range res.Blueprints {
		if len(r.Errors)+len(r.Warnings) > 0 {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func assertIssues(t *testing.T, what string, got, want []issue) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func source(event string) GraphNode {
	return GraphNode{ID: event, Kind: nodes.KindEventSource, Config: json.RawMessage(`{}`)}
}

func evtInput(path string) map[string]nodes.Input {
	return map[string]nodes.Input{"message": {Ref: path}}
}

// del is a delete-message node reading evt.message: valid on a message event
// line and needing nothing else, so it can fill any chain.
func del(id, ref string) GraphNode {
	return GraphNode{ID: id, Kind: nodes.KindDeleteMessage, Name: id, Ref: ref, Config: json.RawMessage(`{}`), Inputs: evtInput("evt.message")}
}

func edge(from, port, to string) Edge { return Edge{From: from, Port: port, To: to} }

// mainGraph is a main blueprint graph with the three event sources first.
func mainGraph(extra []GraphNode, edges ...Edge) Graph {
	ns := []GraphNode{source("message"), source("member_join"), source("join_request")}
	return Graph{Schema: GraphSchemaVersion, Nodes: append(ns, extra...), Edges: append([]Edge{}, edges...)}
}

func mainSet(g Graph) Set {
	return Set{
		Folders:    map[string]string{},
		Blueprints: map[string]SetBlueprint{"main": {Name: "主蓝图", Graph: g}},
	}
}

func subGraph() Graph {
	return Graph{
		Schema: GraphSchemaVersion,
		Nodes:  []GraphNode{{ID: "st", Kind: nodes.KindStart, Config: json.RawMessage(`{"event":"message"}`)}},
		Edges:  []Edge{},
	}
}

// deleteChain is n delete-message nodes d1 → d2 → … hanging off the message source.
func deleteChain(n int) ([]GraphNode, []Edge) {
	var ns []GraphNode
	es := []Edge{}
	prev := "message"
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("d%d", i)
		ns = append(ns, del(id, fmt.Sprintf("a%d", i)))
		es = append(es, edge(prev, "out", id))
		prev = id
	}
	return ns, es
}

func TestValidateSetFindsNothingInACleanMainBlueprint(t *testing.T) {
	g := mainGraph([]GraphNode{
		del("d1", "a1"),
		{ID: "l1", Kind: nodes.KindAddLabels, Name: "加标签", Ref: "l1", Config: json.RawMessage(`{"labels":["广告"]}`)},
		{ID: "r1", Kind: nodes.KindRecordSink, Name: "记录", Ref: "r1", Config: json.RawMessage(`{"image_storage":"metadata"}`)},
	}, edge("message", "out", "d1"), edge("d1", "out", "l1"), edge("l1", "out", "r1"))

	res := validateSet(mainSet(g))

	if got := keysWithIssues(res); len(got) != 0 {
		t.Fatalf("blueprints with issues = %v, want none; main: %v", got, issuesOf(res, "main"))
	}
}

func TestValidateSetFindsNothingInTheEmptySet(t *testing.T) {
	res := validateSet(EmptySet())

	if got := keysWithIssues(res); len(got) != 0 {
		t.Fatalf("blueprints with issues = %v, want none; main: %v", got, issuesOf(res, "main"))
	}
}

func TestValidateSetAllowsMoreThanOneRecordNode(t *testing.T) {
	rec := func(id string) GraphNode {
		return GraphNode{ID: id, Kind: nodes.KindRecordSink, Name: id, Ref: id, Config: json.RawMessage(`{"image_storage":"metadata"}`)}
	}
	g := mainGraph([]GraphNode{rec("r1"), rec("r2")}, edge("message", "out", "r1"), edge("r1", "out", "r2"))

	res := validateSet(mainSet(g))

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{})
}

// A record node that stores images fetches its subject message's media itself, so it needs no event
// source with images on.
func TestValidateSetDoesNotWarnAboutAStoredRecordWithoutImagesOn(t *testing.T) {
	g := mainGraph([]GraphNode{
		{ID: "r1", Kind: nodes.KindRecordSink, Name: "记录", Ref: "r1", Config: json.RawMessage(`{"image_storage":"stored"}`)},
	}, edge("message", "out", "r1"))

	res := validateSet(mainSet(g))

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{})
}

func TestValidateSetRejectsReservedRootsAsBlueprintRefs(t *testing.T) {
	for _, ref := range []string{"evt", "input", "run"} {
		t.Run(ref, func(t *testing.T) {
			ns, es := deleteChain(2)
			ns[1].Ref = ref

			res := validateSet(mainSet(mainGraph(ns, es...)))

			assertIssues(t, "main issues", issuesOf(res, "main"), []issue{{sevError, "nodes/d2/ref", "ref_reserved"}})
		})
	}
}

func TestValidateSetAcceptsRefsThatOnlyStartWithAReservedRoot(t *testing.T) {
	for _, ref := range []string{"evt1", "inputs", "run_2", "src"} {
		t.Run(ref, func(t *testing.T) {
			ns, es := deleteChain(1)
			ns[0].Ref = ref

			res := validateSet(mainSet(mainGraph(ns, es...)))

			assertIssues(t, "main issues", issuesOf(res, "main"), []issue{})
		})
	}
}

func TestValidateSetOnlyWarnsAboutNodesNotReachedFromAnEntry(t *testing.T) {
	g := mainGraph([]GraphNode{del("d1", "a1"), del("d2", "a2"), del("d3", "a3")},
		edge("message", "out", "d1"), edge("d2", "out", "d3"))

	res := validateSet(mainSet(g))

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{
		{sevWarning, "nodes/d2", "unreachable"},
		{sevWarning, "nodes/d3", "unreachable"},
	})
}

func TestValidateSetDoesNotBindTheInputsOfAnUnreachableNode(t *testing.T) {
	cases := []struct {
		name   string
		inputs map[string]nodes.Input
	}{
		{"a reference the event does not have", evtInput("evt.member")},
		{"a required input left empty", nil},
		{"a plain input in the main blueprint", evtInput("input.x")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loose := del("d2", "a2")
			loose.Inputs = c.inputs
			g := mainGraph([]GraphNode{del("d1", "a1"), loose}, edge("message", "out", "d1"))

			res := validateSet(mainSet(g))

			assertIssues(t, "main issues", issuesOf(res, "main"), []issue{{sevWarning, "nodes/d2", "unreachable"}})
		})
	}
}

func TestValidateSetLimitsTheMainBlueprintToFiftyNodesCountingTheSources(t *testing.T) {
	ns, es := deleteChain(48)

	res := validateSet(mainSet(mainGraph(ns, es...)))

	assertIssues(t, "main errors", errorsOf(res, "main"), []issue{{sevError, "graph", "too_many_nodes"}})
}

func TestValidateSetAcceptsAMainBlueprintOfExactlyFiftyNodes(t *testing.T) {
	ns, es := deleteChain(47)

	res := validateSet(mainSet(mainGraph(ns, es...)))

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{})
}

func TestValidateSetRejectsDuplicateNodeIDs(t *testing.T) {
	ns, es := deleteChain(1)
	ns = append(ns, del("d1", "a9"))

	res := validateSet(mainSet(mainGraph(ns, es...)))

	assertIssues(t, "main errors", errorsOf(res, "main"), []issue{{sevError, "nodes/d1", "dup_id"}})
}

func TestValidateSetRejectsDuplicateRefs(t *testing.T) {
	ns, es := deleteChain(2)
	ns[1].Ref = "a1"

	res := validateSet(mainSet(mainGraph(ns, es...)))

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{{sevError, "nodes/d2/ref", "dup_ref"}})
}

func TestValidateSetRejectsAnEdgeToAMissingNode(t *testing.T) {
	g := mainGraph(nil, edge("message", "out", "zz"))

	res := validateSet(mainSet(g))

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{{sevError, "edges/message/out", "edge_dangling"}})
}

func TestValidateSetRejectsAnEdgeFromAMissingNode(t *testing.T) {
	ns, es := deleteChain(1)
	es = append(es, edge("zz", "out", "d1"))

	res := validateSet(mainSet(mainGraph(ns, es...)))

	assertIssues(t, "main errors", errorsOf(res, "main"), []issue{{sevError, "edges/zz/out", "edge_dangling"}})
}

func TestValidateSetRejectsTwoEdgesFromOneExecutionOutput(t *testing.T) {
	g := mainGraph([]GraphNode{del("d1", "a1"), del("d2", "a2")},
		edge("message", "out", "d1"), edge("message", "out", "d2"))

	res := validateSet(mainSet(g))

	assertIssues(t, "main errors", errorsOf(res, "main"), []issue{{sevError, "edges/message/out", "port_dup"}})
}

func TestValidateSetRejectsCycles(t *testing.T) {
	cases := []struct {
		name  string
		nodes []GraphNode
		edges []Edge
		want  []issue
	}{
		{
			"two nodes pointing at each other",
			[]GraphNode{del("d1", "a1"), del("d2", "a2")},
			[]Edge{edge("message", "out", "d1"), edge("d1", "out", "d2"), edge("d2", "out", "d1")},
			[]issue{{sevError, "nodes/d1", "cycle"}, {sevError, "nodes/d2", "cycle"}},
		},
		{
			"a node pointing at itself",
			[]GraphNode{del("d1", "a1")},
			[]Edge{edge("message", "out", "d1"), edge("d1", "out", "d1")},
			[]issue{{sevError, "nodes/d1", "cycle"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(mainSet(mainGraph(c.nodes, c.edges...)))

			assertIssues(t, "main errors", errorsOf(res, "main"), c.want)
		})
	}
}

func TestValidateSetRequiresEveryEventSourceInTheMainBlueprint(t *testing.T) {
	cases := []struct {
		name    string
		present []string
		want    []issue
	}{
		{"no message source", []string{"member_join", "join_request"}, []issue{{sevError, "nodes/message", "entry_missing"}}},
		{"no member join source", []string{"message", "join_request"}, []issue{{sevError, "nodes/member_join", "entry_missing"}}},
		{"no join request source", []string{"message", "member_join"}, []issue{{sevError, "nodes/join_request", "entry_missing"}}},
		{"no source at all", nil, []issue{
			{sevError, "nodes/join_request", "entry_missing"},
			{sevError, "nodes/member_join", "entry_missing"},
			{sevError, "nodes/message", "entry_missing"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{}, Edges: []Edge{}}
			for _, ev := range c.present {
				g.Nodes = append(g.Nodes, source(ev))
			}

			res := validateSet(mainSet(g))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

func TestValidateSetRejectsAnEventSourceThatIsNotOneOfTheThree(t *testing.T) {
	extra := source("message")
	extra.ID = "x1"
	g := mainGraph([]GraphNode{extra})

	res := validateSet(mainSet(g))

	assertIssues(t, "main errors", errorsOf(res, "main"), []issue{{sevError, "nodes/x1", "entry_dup"}})
}

func TestValidateSetRejectsASubBlueprintNamedLikeAnother(t *testing.T) {
	s := mainSet(mainGraph(nil))
	s.Blueprints["k3f9a2"] = SetBlueprint{Name: "主蓝图", Graph: subGraph()}

	res := validateSet(s)

	assertIssues(t, "k3f9a2 dup_name", issuesWithCode(res, "k3f9a2", "dup_name"), []issue{{sevError, "name", "dup_name"}})
	assertIssues(t, "main dup_name", issuesWithCode(res, "main", "dup_name"), []issue{})
}

func TestValidateSetAcceptsDistinctBlueprintNames(t *testing.T) {
	s := mainSet(mainGraph(nil))
	s.Blueprints["k3f9a2"] = SetBlueprint{Name: "广告检测", Graph: subGraph()}

	res := validateSet(s)

	assertIssues(t, "k3f9a2 dup_name", issuesWithCode(res, "k3f9a2", "dup_name"), []issue{})
	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{})
}

func TestValidateSetRejectsABlueprintInAFolderThatDoesNotExist(t *testing.T) {
	s := mainSet(mainGraph(nil))
	s.Folders = map[string]string{"f1": "反垃圾"}
	s.Blueprints["k3f9a2"] = SetBlueprint{Name: "广告检测", Folder: "f9", Graph: subGraph()}

	res := validateSet(s)

	assertIssues(t, "k3f9a2 folder_missing", issuesWithCode(res, "k3f9a2", "folder_missing"), []issue{{sevError, "folder", "folder_missing"}})
	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{})
}

func TestValidateSetAcceptsABlueprintInAnExistingFolder(t *testing.T) {
	s := mainSet(mainGraph(nil))
	s.Folders = map[string]string{"f1": "反垃圾"}
	s.Blueprints["k3f9a2"] = SetBlueprint{Name: "广告检测", Folder: "f1", Graph: subGraph()}

	res := validateSet(s)

	assertIssues(t, "k3f9a2 folder_missing", issuesWithCode(res, "k3f9a2", "folder_missing"), []issue{})
}

// 用户裁定: the main blueprint cannot be put in a folder; the error is not_applicable at folder, in the
// main blueprint's result.
func TestValidateSetRejectsTheMainBlueprintInAnExistingFolder(t *testing.T) {
	s := mainSet(mainGraph(nil))
	s.Folders = map[string]string{"f1": "反垃圾"}
	s.Blueprints["main"] = SetBlueprint{Name: "主蓝图", Folder: "f1", Graph: mainGraph(nil)}

	res := validateSet(s)

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{{sevError, "folder", "not_applicable"}})
	if got := keysWithIssues(res); !slices.Equal(got, []string{"main"}) {
		t.Fatalf("blueprints with issues = %v, want [main]", got)
	}
}

// What else a folder that does not exist adds is the implementation's; not_applicable is there.
func TestValidateSetRejectsTheMainBlueprintInAFolderThatDoesNotExist(t *testing.T) {
	s := mainSet(mainGraph(nil))
	s.Blueprints["main"] = SetBlueprint{Name: "主蓝图", Folder: "f9", Graph: mainGraph(nil)}

	res := validateSet(s)

	assertIssues(t, "main not_applicable", issuesWithCode(res, "main", "not_applicable"), []issue{{sevError, "folder", "not_applicable"}})
}

// Control: the main blueprint in no folder, with a sub blueprint in a folder, has nothing to report.
func TestValidateSetAcceptsTheMainBlueprintInNoFolder(t *testing.T) {
	s := mainSet(mainGraph(nil))
	s.Folders = map[string]string{"f1": "反垃圾"}
	s.Blueprints["k3f9a2"] = SetBlueprint{Name: "广告检测", Folder: "f1", Graph: subGraph()}

	res := validateSet(s)

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{})
	assertIssues(t, "k3f9a2 errors", errorsOf(res, "k3f9a2"), []issue{})
}

// The rule is the main blueprint's alone: a sub blueprint in the very folder the main blueprint is refused
// is fine.
func TestValidateSetAcceptsASubBlueprintInTheFolderTheMainBlueprintIsRefused(t *testing.T) {
	s := mainSet(mainGraph(nil))
	s.Folders = map[string]string{"f1": "反垃圾"}
	s.Blueprints["main"] = SetBlueprint{Name: "主蓝图", Folder: "f1", Graph: mainGraph(nil)}
	s.Blueprints["k3f9a2"] = SetBlueprint{Name: "广告检测", Folder: "f1", Graph: subGraph()}

	res := validateSet(s)

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{{sevError, "folder", "not_applicable"}})
	assertIssues(t, "k3f9a2 errors", errorsOf(res, "k3f9a2"), []issue{})
}

func TestValidateSetGroupsIssuesByBlueprintKey(t *testing.T) {
	ns, es := deleteChain(2)
	ns[1].Ref = "evt"
	s := mainSet(mainGraph(ns, es...))
	s.Folders = map[string]string{}
	s.Blueprints["k3f9a2"] = SetBlueprint{Name: "广告检测", Folder: "f9", Graph: subGraph()}

	res := validateSet(s)

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{{sevError, "nodes/d2/ref", "ref_reserved"}})
	assertIssues(t, "k3f9a2 ref_reserved", issuesWithCode(res, "k3f9a2", "ref_reserved"), []issue{})
	assertIssues(t, "k3f9a2 folder_missing", issuesWithCode(res, "k3f9a2", "folder_missing"), []issue{{sevError, "folder", "folder_missing"}})
}

// kvOn is a main blueprint whose event source of event runs one KV write node
// k1 (ref kvdb1) incrementing key.
func kvOn(event, key string) Set {
	cfg, err := json.Marshal(map[string]any{"op": "incr", "key": key, "max_wait": nodes.KVMaxWaitMin})
	if err != nil {
		panic(err)
	}
	kv := GraphNode{ID: "k1", Kind: nodes.KindKVWrite, Name: "计数", Ref: "kvdb1", Config: cfg}
	return mainSet(mainGraph([]GraphNode{kv}, edge(event, "out", "k1")))
}

func TestValidateSetKVKeyFreeTextFollowsTheEventOfTheLine(t *testing.T) {
	cases := []struct {
		name  string
		event string
		key   string
		want  []issue
	}{
		{"message: a number field of evt is not free text", "message", "warn:{{ evt.sender.id }}", []issue{}},
		{"message: a text field of evt is free text", "message", "warn:{{ evt.message.text }}",
			[]issue{{sevWarning, "nodes/k1/config/key", "kv_key_free_text"}}},
		{"member_join: evt.member.id is a number", "member_join", "warn:{{ evt.member.id }}", []issue{}},
		{"join_request: evt.applicant.id is a number", "join_request", "warn:{{ evt.applicant.id }}", []issue{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(kvOn(c.event, c.key))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

// The same key that is a number on a member_join line is not known to be one
// on a join_request line, whose evt has no member. The unknown field itself is
// reported by the reference and expression checks; only the KV warning is
// asserted here.
func TestValidateSetKVKeyFreeTextUsesTheEvtShapeOfTheLine(t *testing.T) {
	const key = "warn:{{ evt.member.id }}"

	onJoin := validateSet(kvOn("member_join", key))
	onRequest := validateSet(kvOn("join_request", key))

	assertIssues(t, "member_join kv_key_free_text", issuesWithCode(onJoin, "main", "kv_key_free_text"), []issue{})
	assertIssues(t, "join_request kv_key_free_text", issuesWithCode(onRequest, "main", "kv_key_free_text"),
		[]issue{{sevWarning, "nodes/k1/config/key", "kv_key_free_text"}})
}

func labels(id string) GraphNode {
	return GraphNode{ID: id, Kind: nodes.KindAddLabels, Name: id, Ref: id, Config: json.RawMessage(`{"labels":["广告"]}`)}
}

func record(id string) GraphNode {
	return GraphNode{ID: id, Kind: nodes.KindRecordSink, Name: id, Ref: id, Config: json.RawMessage(`{"image_storage":"metadata"}`)}
}

// ban is a ban node whose participant is the reference path.
func ban(id, participant string) GraphNode {
	return GraphNode{ID: id, Kind: nodes.KindBan, Name: id, Ref: id, Config: json.RawMessage(`{}`),
		Inputs: map[string]nodes.Input{"participant": {Ref: participant}}}
}

// G2. The later line is the one whose entry comes later in the event order
// (message, member_join, join_request), whatever the order of the edges in the
// document. The meeting node and what follows it take the earlier event and
// are bound once, so the meeting gives exactly one event_mixed.
func TestValidateSetRejectsMessageAndMemberJoinLinesMeetingAtOneInput(t *testing.T) {
	ns := []GraphNode{labels("l1"), labels("l2"), labels("l3"), record("r1")}
	messageLine := []Edge{edge("message", "out", "l1"), edge("l1", "out", "l3")}
	joinLine := []Edge{edge("member_join", "out", "l2"), edge("l2", "out", "l3")}
	tail := []Edge{edge("l3", "out", "r1")}
	cases := []struct {
		name  string
		edges []Edge
	}{
		{"message line listed first", slices.Concat(messageLine, joinLine, tail)},
		{"member_join line listed first", slices.Concat(joinLine, messageLine, tail)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(mainSet(mainGraph(ns, c.edges...)))

			want := map[string]string{
				"message": "message", "l1": "message", "l3": "message", "r1": "message",
				"member_join": "member_join", "l2": "member_join",
				"join_request": "join_request",
			}
			if got := res.Blueprints["main"].NodeEvents; !maps.Equal(got, want) {
				t.Errorf("node events = %v, want %v", got, want)
			}
			assertIssues(t, "main issues", issuesOf(res, "main"), []issue{{sevError, "edges/l2/out", "event_mixed"}})
		})
	}
}

// All three lines meet at l4: one event_mixed on each of the two later lines.
// The expected order is the one issuesOf sorts by (location, then code).
func TestValidateSetRejectsEachLaterLineWhenThreeEventsMeet(t *testing.T) {
	g := mainGraph([]GraphNode{labels("l1"), labels("l2"), labels("l3"), labels("l4"), record("r1")},
		edge("join_request", "out", "l3"), edge("l3", "out", "l4"),
		edge("member_join", "out", "l2"), edge("l2", "out", "l4"),
		edge("message", "out", "l1"), edge("l1", "out", "l4"),
		edge("l4", "out", "r1"))

	res := validateSet(mainSet(g))

	want := map[string]string{
		"message": "message", "l1": "message", "l4": "message", "r1": "message",
		"member_join": "member_join", "l2": "member_join",
		"join_request": "join_request", "l3": "join_request",
	}
	if got := res.Blueprints["main"].NodeEvents; !maps.Equal(got, want) {
		t.Errorf("node events = %v, want %v", got, want)
	}
	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{
		{sevError, "edges/l2/out", "event_mixed"},
		{sevError, "edges/l3/out", "event_mixed"},
	})
}

// G3.
func TestValidateSetAcceptsTwoMessageLinesMeetingAtOneInput(t *testing.T) {
	cond := GraphNode{ID: "c1", Kind: nodes.KindCondition, Name: "c1", Ref: "c1", Config: json.RawMessage(`{"expr":"evt.message.text == \"a\""}`)}
	g := mainGraph([]GraphNode{cond, labels("l1"), labels("l2"), labels("l3"), record("r1")},
		edge("message", "out", "c1"),
		edge("c1", "yes", "l1"), edge("l1", "out", "l3"),
		edge("c1", "no", "l2"), edge("l2", "out", "l3"),
		edge("l3", "out", "r1"))

	res := validateSet(mainSet(g))

	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{})
}

// G4, G5, G6: a ban node on the message line with the participant filled.
func TestValidateSetBindsAParticipantInputByTheEventOfTheLine(t *testing.T) {
	cases := []struct {
		name string
		ref  string
		want []issue
	}{
		{"G4 a message where a participant goes", "evt.message", []issue{{sevError, "nodes/b1/inputs/participant", "ref_type"}}},
		{"G5 a member_join property on a message line", "evt.member", []issue{{sevError, "nodes/b1/inputs/participant", "ref_unknown"}}},
		{"G6 a plain input in the main blueprint", "input.x", []issue{{sevError, "nodes/b1/inputs/participant", "input_outside_sub"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := mainGraph([]GraphNode{ban("b1", c.ref)}, edge("message", "out", "b1"))

			res := validateSet(mainSet(g))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

func TestValidateSetGivesEachReachedNodeTheEventOfItsLine(t *testing.T) {
	approve := GraphNode{ID: "ap1", Kind: nodes.KindApproveJoinRequest, Name: "ap1", Ref: "ap1", Config: json.RawMessage(`{}`),
		Inputs: map[string]nodes.Input{"join_request": {Ref: "evt.join_request"}}}
	g := mainGraph([]GraphNode{del("d1", "a1"), record("r1"), ban("b1", "evt.member"), approve, del("d2", "a2")},
		edge("message", "out", "d1"), edge("d1", "out", "r1"),
		edge("member_join", "out", "b1"),
		edge("join_request", "out", "ap1"))

	res := validateSet(mainSet(g))

	want := map[string]string{
		"message": "message", "d1": "message", "r1": "message",
		"member_join": "member_join", "b1": "member_join",
		"join_request": "join_request", "ap1": "join_request",
	}
	if got := res.Blueprints["main"].NodeEvents; !maps.Equal(got, want) {
		t.Fatalf("node events = %v, want %v", got, want)
	}
	assertIssues(t, "main issues", issuesOf(res, "main"), []issue{{sevWarning, "nodes/d2", "unreachable"}})
}

// Downstream of a message / member_join meeting the nodes are bound once, by
// the earlier event (message): an input that holds only for message reports
// nothing more, one that holds only for member_join is ref_unknown.
func TestValidateSetBindsWhatFollowsAMeetingByTheEarlierEvent(t *testing.T) {
	cases := []struct {
		name  string
		after GraphNode
		want  []issue
	}{
		{"an input that holds for message", del("d1", "a1"), []issue{{sevError, "edges/l2/out", "event_mixed"}}},
		{"an input that holds only for member_join", ban("b1", "evt.member"), []issue{
			{sevError, "edges/l2/out", "event_mixed"},
			{sevError, "nodes/b1/inputs/participant", "ref_unknown"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := mainGraph([]GraphNode{labels("l1"), labels("l2"), labels("l3"), c.after, record("r1")},
				edge("message", "out", "l1"), edge("l1", "out", "l3"),
				edge("member_join", "out", "l2"), edge("l2", "out", "l3"),
				edge("l3", "out", c.after.ID), edge(c.after.ID, "out", "r1"))

			res := validateSet(mainSet(g))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

const subKey = "k3f9a2"

// uncalledW is the warning every changed sub blueprint carries while no call
// node in the main blueprint names it.
var uncalledW = issue{sevWarning, "graph", "uncalled"}

func startNode(id, event, inputs string) GraphNode {
	return GraphNode{ID: id, Kind: nodes.KindStart, Config: json.RawMessage(`{"event":"` + event + `","inputs":` + inputs + `}`)}
}

// subGraphOf is a sub blueprint graph whose start node st listens to event
// and declares inputs (a JSON array of plain inputs).
func subGraphOf(event, inputs string, extra []GraphNode, edges ...Edge) Graph {
	return Graph{
		Schema: GraphSchemaVersion,
		Nodes:  append([]GraphNode{startNode("st", event, inputs)}, extra...),
		Edges:  append([]Edge{}, edges...),
	}
}

func callNode(id, key string, inputs map[string]nodes.Input) GraphNode {
	return GraphNode{ID: id, Kind: nodes.KindCallBlueprint, Name: id, Ref: id, Config: json.RawMessage(`{"blueprint":"` + key + `"}`), Inputs: inputs}
}

func stopNode(id string) GraphNode {
	return GraphNode{ID: id, Kind: nodes.KindStop, Name: id, Ref: id, Config: json.RawMessage(`{}`)}
}

func refIn(path string) nodes.Input { return nodes.Input{Ref: path} }

func constIn(raw string) nodes.Input { return nodes.Input{Const: json.RawMessage(raw)} }

func withSub(s Set, key string, g Graph) Set {
	s.Blueprints[key] = SetBlueprint{Name: "子蓝图" + key, Graph: g}
	return s
}

func asUnchanged(s Set, key string, version int64) Set {
	b := s.Blueprints[key]
	b.VersionID = &version
	s.Blueprints[key] = b
	return s
}

// callSet is a main blueprint whose source of event runs c1, a call of subKey
// with inputs, plus the sub blueprint g under subKey.
func callSet(event string, inputs map[string]nodes.Input, g Graph) Set {
	main := mainGraph([]GraphNode{callNode("c1", subKey, inputs)}, edge(event, "out", "c1"))
	return withSub(mainSet(main), subKey, g)
}

// assertChecked asserts which blueprints the check returned a result for and
// the complete issue list of each.
func assertChecked(t *testing.T, res Result, want map[string][]issue) {
	t.Helper()
	got := slices.Sorted(maps.Keys(res.Blueprints))
	if keys := slices.Sorted(maps.Keys(want)); !slices.Equal(got, keys) {
		t.Fatalf("checked blueprints = %v, want %v", got, keys)
	}
	for _, k := range got {
		assertIssues(t, k+" issues", issuesOf(res, k), want[k])
	}
}

const adInputs = `[{"id":"i_target","name":"目标","type":"message","required":true},{"id":"i_kw","name":"关键词","type":"text","required":false}]`

// G11.
func TestValidateSetRejectsACallOnALineOfAnotherEvent(t *testing.T) {
	cases := []struct {
		name     string
		subEvent string
		line     string
		want     []issue
	}{
		{"message sub on the member_join line", "message", "member_join", []issue{{sevError, "nodes/c1", "callee_event"}}},
		{"message sub on the join_request line", "message", "join_request", []issue{{sevError, "nodes/c1", "callee_event"}}},
		{"message sub on the message line", "message", "message", []issue{}},
		{"member_join sub on the member_join line", "member_join", "member_join", []issue{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(callSet(c.line, nil, subGraphOf(c.subEvent, `[]`, nil)))

			assertChecked(t, res, map[string][]issue{"main": c.want, subKey: {}})
		})
	}
}

// G12, G13. Inputs of a call node are stored by plain input ID, so filling one
// by its name is an unknown input and leaves the required one empty.
func TestValidateSetMatchesTheInputsOfACallToThePlainInputs(t *testing.T) {
	cases := []struct {
		name   string
		inputs map[string]nodes.Input
		want   []issue
	}{
		{"G12 required input left empty", map[string]nodes.Input{"i_kw": constIn(`"价格"`)},
			[]issue{{sevError, "nodes/c1/inputs/i_target", "input_required"}}},
		{"required filled, optional left empty", map[string]nodes.Input{"i_target": refIn("evt.message")}, []issue{}},
		{"required and optional filled", map[string]nodes.Input{"i_target": refIn("evt.message"), "i_kw": constIn(`"价格"`)}, []issue{}},
		{"G13 an input the sub blueprint no longer declares",
			map[string]nodes.Input{"i_target": refIn("evt.message"), "i_old": constIn(`"x"`)},
			[]issue{{sevError, "nodes/c1/inputs/i_old", "input_unknown"}}},
		{"an input filled by name instead of ID", map[string]nodes.Input{"目标": refIn("evt.message")}, []issue{
			{sevError, "nodes/c1/inputs/i_target", "input_required"},
			{sevError, "nodes/c1/inputs/目标", "input_unknown"},
		}},
		{"a participant where the message input goes", map[string]nodes.Input{"i_target": refIn("evt.sender")},
			[]issue{{sevError, "nodes/c1/inputs/i_target", "ref_type"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(callSet("message", c.inputs, subGraphOf("message", adInputs, nil)))

			assertChecked(t, res, map[string][]issue{"main": c.want, subKey: {}})
		})
	}
}

// An unchanged sub blueprint is not checked itself (its own reserved ref goes
// unreported) but its signature still holds its callers to the inputs.
func TestValidateSetTakesOnlyTheSignatureOfAnUnchangedSubBlueprint(t *testing.T) {
	sp := stopNode("sp")
	sp.Ref = "evt"
	g := subGraphOf("message", adInputs, []GraphNode{sp}, edge("st", "out", "sp"))
	s := asUnchanged(callSet("message", nil, g), subKey, 7)

	res := validateSet(s)

	assertChecked(t, res, map[string][]issue{"main": {{sevError, "nodes/c1/inputs/i_target", "input_required"}}})
}

func TestValidateSetRejectsACallOfASubBlueprintThatIsNotInTheSet(t *testing.T) {
	for _, key := range []string{"k404", "main"} {
		t.Run(key, func(t *testing.T) {
			g := mainGraph([]GraphNode{callNode("c1", key, map[string]nodes.Input{"i_x": constIn(`"x"`)}), del("d1", "a1")},
				edge("message", "out", "c1"), edge("c1", "out", "d1"))

			res := validateSet(mainSet(g))

			assertChecked(t, res, map[string][]issue{"main": {{sevError, "nodes/c1/config/blueprint", "callee_missing"}}})
		})
	}
}

func TestValidateSetGivesACallNodeTheOutAndFailedExecutionOutputs(t *testing.T) {
	cases := []struct {
		name string
		port string
		want []issue
	}{
		{"out", "out", []issue{}},
		{"failed", "failed", []issue{}},
		{"a port a call node does not have", "yes", []issue{
			{sevError, "edges/c1/yes", "edge_endpoint_invalid"},
			{sevWarning, "nodes/d1", "unreachable"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			main := mainGraph([]GraphNode{callNode("c1", subKey, nil), del("d1", "a1")},
				edge("message", "out", "c1"), edge("c1", c.port, "d1"))
			s := withSub(mainSet(main), subKey, subGraphOf("message", `[]`, nil))

			res := validateSet(s)

			assertChecked(t, res, map[string][]issue{"main": c.want, subKey: {}})
		})
	}
}

// G14. A misplaced node reports only kind_placement: a call node inside a sub
// blueprint is not also judged as a call.
func TestValidateSetRejectsKindsPlacedInTheWrongBlueprint(t *testing.T) {
	t.Run("call node in a sub blueprint", func(t *testing.T) {
		g := subGraphOf("message", `[]`, []GraphNode{callNode("c9", subKey, nil)}, edge("st", "out", "c9"))

		res := validateSet(callSet("message", nil, g))

		assertChecked(t, res, map[string][]issue{"main": {}, subKey: {{sevError, "nodes/c9", "kind_placement"}}})
	})
	t.Run("call node with a malformed key, unconnected, in a sub blueprint", func(t *testing.T) {
		g := subGraphOf("message", `[]`, []GraphNode{callNode("c9", "不是键", map[string]nodes.Input{"i_x": constIn(`"x"`)})})

		res := validateSet(callSet("message", nil, g))

		assertChecked(t, res, map[string][]issue{"main": {}, subKey: {{sevError, "nodes/c9", "kind_placement"}}})
	})
	t.Run("start node in the main blueprint", func(t *testing.T) {
		res := validateSet(mainSet(mainGraph([]GraphNode{startNode("st", "message", `[]`)})))

		assertChecked(t, res, map[string][]issue{"main": {{sevError, "nodes/st", "kind_placement"}}})
	})
	t.Run("start node of an unknown event in the main blueprint", func(t *testing.T) {
		res := validateSet(mainSet(mainGraph([]GraphNode{startNode("st", "nope", `[]`)})))

		assertChecked(t, res, map[string][]issue{"main": {{sevError, "nodes/st", "kind_placement"}}})
	})
	t.Run("stop node in the main blueprint", func(t *testing.T) {
		res := validateSet(mainSet(mainGraph([]GraphNode{stopNode("sp")}, edge("message", "out", "sp"))))

		assertChecked(t, res, map[string][]issue{"main": {{sevError, "nodes/sp", "kind_placement"}}})
	})
	t.Run("stop node in a sub blueprint", func(t *testing.T) {
		g := subGraphOf("message", `[]`, []GraphNode{stopNode("sp")}, edge("st", "out", "sp"))

		res := validateSet(callSet("message", nil, g))

		assertChecked(t, res, map[string][]issue{"main": {}, subKey: {}})
	})
}

func TestValidateSetRequiresExactlyOneStartNodeInASubBlueprint(t *testing.T) {
	t.Run("none", func(t *testing.T) {
		s := withSub(mainSet(mainGraph(nil)), subKey, Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{}, Edges: []Edge{}})

		res := validateSet(s)

		assertChecked(t, res, map[string][]issue{"main": {}, subKey: {{sevError, "graph", "entry_missing"}, uncalledW}})
	})
	t.Run("two", func(t *testing.T) {
		g := subGraphOf("message", `[]`, []GraphNode{startNode("st2", "message", `[]`)})

		res := validateSet(callSet("message", nil, g))

		assertChecked(t, res, map[string][]issue{
			"main": {{sevError, "nodes/c1", "callee_broken"}},
			subKey: {{sevError, "nodes/st2", "entry_dup"}},
		})
	})
	t.Run("one", func(t *testing.T) {
		res := validateSet(callSet("message", nil, subGraphOf("message", `[]`, nil)))

		assertChecked(t, res, map[string][]issue{"main": {}, subKey: {}})
	})
}

// The sub blueprints here are not called, so each also carries uncalled; that
// keeps the start node's own issues apart from what a caller would report.
func TestValidateSetChecksThePlainInputsOfTheStartNode(t *testing.T) {
	cases := []struct {
		name   string
		inputs string
		want   []issue
	}{
		{"duplicate ID",
			`[{"id":"i_a","name":"甲","type":"text"},{"id":"i_a","name":"乙","type":"text"}]`,
			[]issue{{sevError, "nodes/st/config/inputs/1/id", "duplicate"}, uncalledW}},
		{"duplicate name",
			`[{"id":"i_a","name":"甲","type":"text"},{"id":"i_b","name":"甲","type":"text"}]`,
			[]issue{{sevError, "nodes/st/config/inputs/1/name", "duplicate"}, uncalledW}},
		{"a message input with a default",
			`[{"id":"i_a","name":"甲","type":"message","default":"x"}]`,
			[]issue{{sevError, "nodes/st/config/inputs/0/default", "not_applicable"}, uncalledW}},
		{"a participant input with a default",
			`[{"id":"i_a","name":"甲","type":"participant","default":1}]`,
			[]issue{{sevError, "nodes/st/config/inputs/0/default", "not_applicable"}, uncalledW}},
		{"defaults on text, number and bool, none on message",
			`[{"id":"i_t","name":"文字","type":"text","default":"价格"},{"id":"i_n","name":"数字","type":"number","default":3},` +
				`{"id":"i_b","name":"真假","type":"bool","default":true},{"id":"i_m","name":"消息","type":"message"}]`,
			[]issue{uncalledW}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := withSub(mainSet(mainGraph(nil)), subKey, subGraphOf("message", c.inputs, nil))

			res := validateSet(s)

			assertChecked(t, res, map[string][]issue{"main": {}, subKey: c.want})
		})
	}
}

// G17.
func TestValidateSetWarnsAboutASubBlueprintTheMainBlueprintDoesNotCall(t *testing.T) {
	t.Run("not called", func(t *testing.T) {
		res := validateSet(withSub(mainSet(mainGraph(nil)), subKey, subGraphOf("message", `[]`, nil)))

		assertChecked(t, res, map[string][]issue{"main": {}, subKey: {uncalledW}})
	})
	t.Run("called", func(t *testing.T) {
		res := validateSet(callSet("message", nil, subGraphOf("message", `[]`, nil)))

		assertChecked(t, res, map[string][]issue{"main": {}, subKey: {}})
	})
}

// G23 and ruling 4: a sub blueprint is broken when its signature cannot be
// worked out, and then each node calling it gets one callee_broken; that
// node's filled inputs, its outputs and the rest of the main blueprint are not
// judged against it. The broken one reports its own issues only when changed.
func TestValidateSetReportsABrokenSubBlueprintOnlyOnItsCallers(t *testing.T) {
	const xInput = `[{"id":"i_x","name":"x","type":"text"}]`
	twoStarts := subGraphOf("message", xInput, []GraphNode{startNode("st2", "message", xInput)})
	wrongSchema := subGraphOf("message", xInput, nil)
	wrongSchema.Schema = 3
	cases := []struct {
		name string
		bad  Graph
		own  []issue
	}{
		{"wrong schema", wrongSchema, []issue{{sevError, "graph", "schema"}}},
		{"no start node", Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{}, Edges: []Edge{}}, []issue{{sevError, "graph", "entry_missing"}}},
		{"two start nodes", twoStarts, []issue{{sevError, "nodes/st2", "entry_dup"}}},
		{"start node config with an error",
			subGraphOf("message", `[{"id":"i_x","name":"x","type":"text"},{"id":"i_x","name":"y","type":"text"}]`, nil),
			[]issue{{sevError, "nodes/st/config/inputs/1/id", "duplicate"}}},
	}
	build := func(bad Graph) Set {
		main := mainGraph([]GraphNode{
			callNode("c1", "kbad", map[string]nodes.Input{"i_x": constIn(`"x"`), "i_gone": constIn(`1`)}),
			callNode("c2", "kok", map[string]nodes.Input{"i_target": refIn("evt.message")}),
			callNode("c3", "kbad", nil),
			del("d1", "a1"),
		}, edge("message", "out", "c1"), edge("c1", "out", "c2"), edge("c2", "out", "c3"), edge("c3", "failed", "d1"))
		s := withSub(mainSet(main), "kok", subGraphOf("message", `[{"id":"i_target","name":"目标","type":"message","required":true}]`, nil))
		return withSub(s, "kbad", bad)
	}
	broken := []issue{{sevError, "nodes/c1", "callee_broken"}, {sevError, "nodes/c3", "callee_broken"}}
	for _, c := range cases {
		t.Run(c.name+", unchanged", func(t *testing.T) {
			res := validateSet(asUnchanged(build(c.bad), "kbad", 7))

			assertChecked(t, res, map[string][]issue{"main": broken, "kok": {}})
		})
		t.Run(c.name+", changed", func(t *testing.T) {
			res := validateSet(build(c.bad))

			assertChecked(t, res, map[string][]issue{"main": broken, "kok": {}, "kbad": c.own})
		})
	}
	t.Run("readable", func(t *testing.T) {
		res := validateSet(build(subGraphOf("message", `[{"id":"i_x","name":"x","type":"text"},{"id":"i_gone","name":"gone","type":"number"}]`, nil)))

		assertChecked(t, res, map[string][]issue{"main": {}, "kok": {}, "kbad": {}})
	})
}

// An error further down a sub blueprint leaves its signature readable, so the
// caller is checked by the signature as usual and is not callee_broken.
func TestValidateSetChecksCallsOfASubBlueprintWithAnErrorPastTheStartNode(t *testing.T) {
	cond := GraphNode{ID: "cd", Kind: nodes.KindCondition, Name: "cd", Ref: "cd", Config: json.RawMessage(`{"expr":""}`)}
	g := subGraphOf("message", `[{"id":"i_target","name":"目标","type":"message","required":true}]`, []GraphNode{cond}, edge("st", "out", "cd"))
	required := []issue{{sevError, "nodes/c1/inputs/i_target", "input_required"}}

	t.Run("changed", func(t *testing.T) {
		res := validateSet(callSet("message", nil, g))

		assertChecked(t, res, map[string][]issue{"main": required, subKey: {{sevError, "nodes/cd/config/expr", "required"}}})
	})
	t.Run("unchanged", func(t *testing.T) {
		res := validateSet(asUnchanged(callSet("message", nil, g), subKey, 7))

		assertChecked(t, res, map[string][]issue{"main": required})
	})
}

// G16. Only a sub blueprint that is not in the base commit (BaseKeys) is held
// to the limit, and only while the set has more sub blueprints than the limit;
// the main blueprint does not count.
func TestValidateSetHoldsOnlyNewSubBlueprintsToTheLimit(t *testing.T) {
	cases := []struct {
		name      string
		limit     int
		base      []string
		unchanged []string
		subs      []string
		want      map[string][]issue
	}{
		{"one new over the limit, an existing one changed", 2, []string{"ka", "kb"}, []string{"ka"}, []string{"ka", "kb", "kc"},
			map[string][]issue{"main": {}, "kb": {}, "kc": {{sevError, "graph", "limit"}}}},
		{"one new reaching the limit", 2, []string{"ka"}, []string{"ka"}, []string{"ka", "kb"},
			map[string][]issue{"main": {}, "kb": {}}},
		{"the main blueprint does not count", 1, nil, nil, []string{"ka"},
			map[string][]issue{"main": {}, "ka": {}}},
		{"one deleted and one new at the limit", 2, []string{"ka", "kb"}, []string{"ka"}, []string{"ka", "kc"},
			map[string][]issue{"main": {}, "kc": {}}},
		{"existing ones over a lowered limit", 1, []string{"ka", "kb"}, []string{"ka"}, []string{"ka", "kb"},
			map[string][]issue{"main": {}, "kb": {}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var ns []GraphNode
			var es []Edge
			prev := "message"
			for i, k := range c.subs {
				id := fmt.Sprintf("c%d", i+1)
				ns = append(ns, callNode(id, k, nil))
				es = append(es, edge(prev, "out", id))
				prev = id
			}
			s := mainSet(mainGraph(ns, es...))
			for _, k := range c.subs {
				s = withSub(s, k, subGraphOf("message", `[]`, nil))
			}
			for i, k := range c.unchanged {
				s = asUnchanged(s, k, int64(i+1))
			}
			res := ValidateSet(context.Background(), s, ValidateOptions{SubLimit: c.limit, BaseKeys: c.base})

			assertChecked(t, res, c.want)
		})
	}
}

// A sub blueprint binds input.<name> by the type its start node declares.
func TestValidateSetBindsPlainInputsInsideASubBlueprint(t *testing.T) {
	cases := []struct {
		name  string
		typ   string
		path  string
		want  []issue
		value nodes.Input
	}{
		{"a declared message input", "message", "input.目标", []issue{}, refIn("evt.message")},
		{"a declared participant where a message goes", "participant", "input.目标",
			[]issue{{sevError, "nodes/d1/inputs/message", "ref_type"}}, refIn("evt.sender")},
		{"a name the start node does not declare", "message", "input.别的",
			[]issue{{sevError, "nodes/d1/inputs/message", "ref_unknown"}}, refIn("evt.message")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := del("d1", "a1")
			d.Inputs = evtInput(c.path)
			inputs := `[{"id":"i_target","name":"目标","type":"` + c.typ + `","required":true}]`
			g := subGraphOf("message", inputs, []GraphNode{d}, edge("st", "out", "d1"))

			res := validateSet(callSet("message", map[string]nodes.Input{"i_target": c.value}, g))

			assertChecked(t, res, map[string][]issue{"main": {}, subKey: c.want})
		})
	}
}

// impl-notes「检查作用域」: inside a sub blueprint a KV key reads the type of
// input.<name> from the start node.
func TestValidateSetKVKeyFreeTextFollowsThePlainInputType(t *testing.T) {
	const inputs = `[{"id":"i_uid","name":"uid","type":"number","required":true},{"id":"i_word","name":"word","type":"text","required":true}]`
	cases := []struct {
		name string
		key  string
		want []issue
	}{
		{"a number input", "warn:{{ input.uid }}", []issue{}},
		{"a text input", "warn:{{ input.word }}", []issue{{sevWarning, "nodes/k1/config/key", "kv_key_free_text"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := json.Marshal(map[string]any{"op": "incr", "key": c.key, "max_wait": nodes.KVMaxWaitMin})
			if err != nil {
				t.Fatal(err)
			}
			kv := GraphNode{ID: "k1", Kind: nodes.KindKVWrite, Name: "计数", Ref: "kvdb1", Config: cfg}
			g := subGraphOf("message", inputs, []GraphNode{kv}, edge("st", "out", "k1"))

			res := validateSet(callSet("message", map[string]nodes.Input{"i_uid": constIn(`1`), "i_word": constIn(`"a"`)}, g))

			assertChecked(t, res, map[string][]issue{"main": {}, subKey: c.want})
		})
	}
}

// The start node's ID is free; like an event source it has no ref name.
func TestValidateSetRejectsARefNameOnTheStartNode(t *testing.T) {
	cases := []struct {
		name string
		ref  string
		want []issue
	}{
		{"no ref name", "", []issue{}},
		{"a ref name", "s1", []issue{{sevError, "nodes/entry1/ref", "ref_invalid"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := startNode("entry1", "message", `[]`)
			st.Ref = c.ref
			g := Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{st, del("d1", "a1")}, Edges: []Edge{edge("entry1", "out", "d1")}}

			res := validateSet(callSet("message", nil, g))

			assertChecked(t, res, map[string][]issue{"main": {}, subKey: c.want})
		})
	}
}

// enrichSub is a sub blueprint called from the message line whose start node
// st turns on the references enrichment.
func enrichSub() Set {
	st := GraphNode{ID: "st", Kind: nodes.KindStart,
		Config: json.RawMessage(`{"event":"message","inputs":[{"id":"i_kw","name":"关键词","type":"text"}],"enrich":{"references":true}}`)}
	return callSet("message", nil, Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{st}, Edges: []Edge{}})
}

func TestValidateSetWarnsAboutAnUngrantedEnrichmentOnTheStartNode(t *testing.T) {
	cases := []struct {
		name   string
		grants grants.Set
		want   []issue
	}{
		{"not granted", grants.Set{}, []issue{{sevWarning, "nodes/st/config/enrich/references", "grant_off"}}},
		{"granted", grants.Set{References: true}, []issue{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gs := c.grants

			res := ValidateSet(context.Background(), enrichSub(), ValidateOptions{Grants: &gs})

			assertChecked(t, res, map[string][]issue{"main": {}, subKey: c.want})
		})
	}
}

func TestTurnOffSwitchesOffAnUngrantedEnrichmentOnTheStartNode(t *testing.T) {
	s, off := TurnOff(enrichSub(), grants.Set{})

	want := map[string][]TurnedOff{subKey: {{NodeID: "st", Field: "references"}}}
	if !maps.EqualFunc(off, want, slices.Equal) {
		t.Fatalf("turned off = %v, want %v", off, want)
	}
	g := s.Blueprints[subKey].Graph
	k, _ := nodes.Get(nodes.KindStart)
	cfg, errs := k.ParseConfig(g.Nodes[0].Config)
	if len(errs) != 0 {
		t.Fatalf("start config after turning off: %v", errs)
	}
	if got := cfg.(*nodes.StartConfig).Enrich; got != (nodes.Enrich{}) {
		t.Errorf("enrich after turning off = %+v, want all off", got)
	}
	wantSig := nodes.Signature{Event: "message", Inputs: []nodes.PlainInput{{ID: "i_kw", Name: "关键词", Type: "text"}}}
	if got := Signature(g); !reflect.DeepEqual(got, wantSig) {
		t.Errorf("signature after turning off = %+v, want %+v", got, wantSig)
	}
}

func TestTurnOffLeavesAGrantedEnrichmentOnTheStartNode(t *testing.T) {
	in := enrichSub()
	before := string(in.Blueprints[subKey].Graph.Nodes[0].Config)

	s, off := TurnOff(in, grants.Set{References: true})

	if len(off) != 0 {
		t.Fatalf("turned off = %v, want nothing", off)
	}
	if got := string(s.Blueprints[subKey].Graph.Nodes[0].Config); got != before {
		t.Errorf("start config = %s, want it unchanged: %s", got, before)
	}
}

// impl-notes「US2 裁定」: a call on a line of another event reports callee_event alone; its inputs are
// not also checked against a signature that does not apply there.
func TestValidateSetDoesNotCheckTheInputsOfACallOnTheWrongEvent(t *testing.T) {
	inputs := map[string]nodes.Input{"i_old": constIn(`"x"`)}

	res := validateSet(callSet("member_join", inputs, subGraphOf("message", adInputs, nil)))

	assertChecked(t, res, map[string][]issue{"main": {{sevError, "nodes/c1", "callee_event"}}, subKey: {}})
}

// impl-notes「检查作用域」: conditions and KV keys in a sub blueprint read input.<name> with the type
// the start node declares.
func TestValidateSetTypesPlainInputsInSubBlueprintExpressions(t *testing.T) {
	const inputs = `[{"id":"i_n","name":"n","type":"number","required":true},{"id":"i_t","name":"t","type":"text","required":true}]`
	filled := map[string]nodes.Input{"i_n": constIn(`1`), "i_t": constIn(`"a"`)}
	cond := func(expr string) GraphNode {
		cfg, err := json.Marshal(map[string]string{"expr": expr})
		if err != nil {
			panic(err)
		}
		return GraphNode{ID: "cd", Kind: nodes.KindCondition, Name: "cd", Ref: "cd", Config: cfg}
	}
	kv := func(key string) GraphNode {
		cfg, err := json.Marshal(map[string]any{"op": "incr", "key": key, "max_wait": nodes.KVMaxWaitMin})
		if err != nil {
			panic(err)
		}
		return GraphNode{ID: "cd", Kind: nodes.KindKVWrite, Name: "cd", Ref: "kvdb1", Config: cfg}
	}
	cases := []struct {
		name string
		node GraphNode
		want []issue
	}{
		{"condition on a number input", cond(`input.n > 3`), []issue{}},
		{"condition on a text input", cond(`input.t == "a"`), []issue{}},
		// An undeclared input is reported twice at one location, by the reference check (ref_unknown) and the
		// expression check (expr_unknown_field); impl-notes「检查作用域」leaves deduplicating them open.
		{"condition on an undeclared input", cond(`input.x == 1`), []issue{
			{sevError, "nodes/cd/config/expr", "expr_unknown_field"},
			{sevError, "nodes/cd/config/expr", "ref_unknown"},
		}},
		{"KV key from a number input", kv(`warn:{{ input.n }}`), []issue{}},
		{"KV key from an undeclared input", kv(`warn:{{ input.x }}`), []issue{
			{sevError, "nodes/cd/config/key", "expr_unknown_field"},
			{sevError, "nodes/cd/config/key", "ref_unknown"},
			{sevWarning, "nodes/cd/config/key", "kv_key_free_text"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := subGraphOf("message", inputs, []GraphNode{c.node}, edge("st", "out", "cd"))

			res := validateSet(callSet("message", filled, g))

			assertChecked(t, res, map[string][]issue{"main": {}, subKey: c.want})
		})
	}
}

// The four plain input limits blueprint-options reports are the limits the check enforces: each case at
// the limit passes and one past it is rejected. The sub blueprints are not called, hence uncalled.
func TestValidateSetEnforcesThePlainInputLimits(t *testing.T) {
	plain := func(i int) string { return fmt.Sprintf(`{"id":"i_%d","name":"n%d","type":"text"}`, i, i) }
	many := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = plain(i)
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	one := func(field, value string) string {
		return `[{"id":"i_a","name":"a","type":"text",` + field + `:` + value + `}]`
	}
	quoted := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	cases := []struct {
		name   string
		inputs string
		want   []issue
	}{
		{"20 inputs", many(20), []issue{uncalledW}},
		{"21 inputs", many(21), []issue{{sevError, "nodes/st/config/inputs", "too_many"}, uncalledW}},
		{"a 32 character name", `[{"id":"i_a","name":` + quoted(strings.Repeat("名", 32)) + `,"type":"text"}]`, []issue{uncalledW}},
		{"a 33 character name", `[{"id":"i_a","name":` + quoted(strings.Repeat("名", 33)) + `,"type":"text"}]`,
			[]issue{{sevError, "nodes/st/config/inputs/0/name", "too_long"}, uncalledW}},
		{"a 120 character help", one(`"help"`, quoted(strings.Repeat("说", 120))), []issue{uncalledW}},
		{"a 121 character help", one(`"help"`, quoted(strings.Repeat("说", 121))),
			[]issue{{sevError, "nodes/st/config/inputs/0/help", "too_long"}, uncalledW}},
		{"a 2000 character text default", one(`"default"`, quoted(strings.Repeat("字", 2000))), []issue{uncalledW}},
		{"a 2001 character text default", one(`"default"`, quoted(strings.Repeat("字", 2001))),
			[]issue{{sevError, "nodes/st/config/inputs/0/default", "too_long"}, uncalledW}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(withSub(mainSet(mainGraph(nil)), subKey, subGraphOf("message", c.inputs, nil)))

			assertChecked(t, res, map[string][]issue{"main": {}, subKey: c.want})
		})
	}
}

func TestValidateSetLimitsATextConstantOnACallNodeTo2000Characters(t *testing.T) {
	const inputs = `[{"id":"i_t","name":"t","type":"text","required":true}]`
	quoted := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	cases := []struct {
		name string
		n    int
		want []issue
	}{
		{"2000 characters", 2000, []issue{}},
		{"2001 characters", 2001, []issue{{sevError, "nodes/c1/inputs/i_t", "too_long"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			filled := map[string]nodes.Input{"i_t": constIn(quoted(strings.Repeat("字", c.n)))}

			res := validateSet(callSet("message", filled, subGraphOf("message", inputs, nil)))

			assertChecked(t, res, map[string][]issue{"main": c.want, subKey: {}})
		})
	}
}

func TestStaticOptionsReportThePlainInputLimitsAndTypes(t *testing.T) {
	o := StaticOptions()

	got := [4]int{o.Limits.PlainInputs, o.Limits.PlainInputName, o.Limits.PlainInputHelp, o.Limits.TextConst}
	if want := [4]int{20, 32, 120, 2000}; got != want {
		t.Errorf("plain_inputs, plain_input_name, plain_input_help, text_const = %v, want %v", got, want)
	}
	if want := []string{"message", "participant", "text", "number", "bool"}; !slices.Equal(o.PlainTypes, want) {
		t.Errorf("plain_types = %v, want %v", o.PlainTypes, want)
	}
}

const allQuick = `{"not_admin":true,"not_bot":true,"not_auto_forward":true,"not_edited":true}`

func quickNode(id, cfg string) GraphNode {
	return GraphNode{ID: id, Kind: nodes.KindQuickCondition, Name: id, Ref: id, Config: json.RawMessage(cfg)}
}

// switchNode has one branch per ID, each testing the message text against that ID.
func switchNode(id string, branchIDs ...string) GraphNode {
	bs := make([]map[string]string, len(branchIDs))
	for i, b := range branchIDs {
		bs[i] = map[string]string{"id": b, "expr": `evt.message.text == "` + b + `"`}
	}
	cfg, err := json.Marshal(map[string]any{"branches": bs})
	if err != nil {
		panic(err)
	}
	return GraphNode{ID: id, Kind: nodes.KindSwitch, Name: id, Ref: id, Config: cfg}
}

func condNode(id, expr string) GraphNode {
	cfg, err := json.Marshal(map[string]string{"expr": expr})
	if err != nil {
		panic(err)
	}
	return GraphNode{ID: id, Kind: nodes.KindCondition, Name: id, Ref: id, Config: cfg}
}

// kvExists is a KV read node whose blueprint variable kvdb1 has the bool field value.
func kvExists(id string) GraphNode {
	cfg, err := json.Marshal(map[string]any{"op": "exists", "key": "k", "max_wait": nodes.KVMaxWaitMin})
	if err != nil {
		panic(err)
	}
	return GraphNode{ID: id, Kind: nodes.KindKVRead, Name: id, Ref: "kvdb1", Config: cfg}
}

func branchIDs(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("b%d", i+1)
	}
	return out
}

// G15 and FR-037: at most 20 branches, IDs unique in the node.
func TestValidateSetChecksTheBranchesOfASwitch(t *testing.T) {
	cases := []struct {
		name string
		s1   GraphNode
		want []issue
	}{
		{"20 branches", switchNode("s1", branchIDs(20)...), []issue{}},
		{"G15 21 branches", switchNode("s1", branchIDs(21)...), []issue{{sevError, "nodes/s1/config/branches", "too_many"}}},
		{"a branch ID used twice", switchNode("s1", "b1", "b1"), []issue{{sevError, "nodes/s1/config/branches/1/id", "duplicate"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(mainSet(mainGraph([]GraphNode{c.s1}, edge("message", "out", "s1"))))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

func TestValidateSetGivesASwitchOneOutputPerBranchAndElse(t *testing.T) {
	cases := []struct {
		name string
		port string
		want []issue
	}{
		{"a branch", "b2", []issue{}},
		{"else", "else", []issue{}},
		{"a branch the switch does not have", "b9", []issue{
			{sevError, "edges/s1/b9", "edge_endpoint_invalid"},
			{sevWarning, "nodes/d1", "unreachable"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := mainGraph([]GraphNode{switchNode("s1", "b1", "b2"), del("d1", "a1")},
				edge("message", "out", "s1"), edge("s1", c.port, "d1"))

			res := validateSet(mainSet(g))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

// G18, G19 (research R6): evt.sender may be nil (an anonymous admin) unless
// every path to the reader passes the yes of a quick condition with not_admin
// ticked.
func TestValidateSetNarrowsEvtSenderOnlyBehindNotAdmin(t *testing.T) {
	maybeNil := []issue{{sevWarning, "nodes/b1/inputs/participant", "maybe_nil"}}
	cases := []struct {
		name  string
		nodes []GraphNode
		edges []Edge
		want  []issue
	}{
		{"G18 behind the yes of not_admin", []GraphNode{quickNode("q1", allQuick), ban("b1", "evt.sender")},
			[]Edge{edge("message", "out", "q1"), edge("q1", "yes", "b1")}, []issue{}},
		{"G18 behind two quick conditions in a row", []GraphNode{quickNode("q1", `{"not_bot":true}`), quickNode("q2", `{"not_admin":true}`), ban("b1", "evt.sender")},
			[]Edge{edge("message", "out", "q1"), edge("q1", "yes", "q2"), edge("q2", "yes", "b1")}, []issue{}},
		{"G19 one path through yes, one through no", []GraphNode{quickNode("q1", allQuick), ban("b1", "evt.sender")},
			[]Edge{edge("message", "out", "q1"), edge("q1", "yes", "b1"), edge("q1", "no", "b1")}, maybeNil},
		{"G19 one path around the quick condition", []GraphNode{condNode("c0", `evt.message.text == "a"`), quickNode("q1", allQuick), ban("b1", "evt.sender")},
			[]Edge{edge("message", "out", "c0"), edge("c0", "yes", "q1"), edge("q1", "yes", "b1"), edge("c0", "no", "b1")}, maybeNil},
		{"behind the no of not_admin", []GraphNode{quickNode("q1", allQuick), ban("b1", "evt.sender")},
			[]Edge{edge("message", "out", "q1"), edge("q1", "no", "b1")}, maybeNil},
		{"behind a quick condition without not_admin", []GraphNode{quickNode("q1", `{"not_bot":true,"not_edited":true}`), ban("b1", "evt.sender")},
			[]Edge{edge("message", "out", "q1"), edge("q1", "yes", "b1")}, maybeNil},
		{"behind a quick condition with not_admin unticked", []GraphNode{quickNode("q1", `{"not_admin":false,"not_bot":true}`), ban("b1", "evt.sender")},
			[]Edge{edge("message", "out", "q1"), edge("q1", "yes", "b1")}, maybeNil},
		{"no quick condition", []GraphNode{ban("b1", "evt.sender")}, []Edge{edge("message", "out", "b1")}, maybeNil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(mainSet(mainGraph(c.nodes, c.edges...)))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

// The same narrowing for an expression reading evt.sender. Without it the
// expression check's own expr_maybe_nil stays.
func TestValidateSetNarrowsEvtSenderInExpressionsBehindNotAdmin(t *testing.T) {
	cases := []struct {
		name string
		q1   string
		want []issue
	}{
		{"behind not_admin", allQuick, []issue{}},
		{"behind a quick condition without not_admin", `{"not_bot":true}`, []issue{{sevWarning, "nodes/cd/config/expr", "expr_maybe_nil"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := mainGraph([]GraphNode{quickNode("q1", c.q1), condNode("cd", `evt.sender.is_premium`)},
				edge("message", "out", "q1"), edge("q1", "yes", "cd"))

			res := validateSet(mainSet(g))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

// research R6: properties that may not exist are maybe_nil wherever they are
// read; not_admin narrows only evt.sender.
func TestValidateSetWarnsAboutReferencesToPropertiesThatMayNotExist(t *testing.T) {
	cases := []struct {
		name  string
		event string
		nodes []GraphNode
		edges []Edge
		want  []issue
	}{
		{"evt.reply_message", "message", []GraphNode{del("d1", "a1")}, []Edge{edge("message", "out", "d1")},
			[]issue{{sevWarning, "nodes/d1/inputs/message", "maybe_nil"}}},
		{"evt.reply_message behind not_admin", "message", []GraphNode{quickNode("q1", allQuick), del("d1", "a1")},
			[]Edge{edge("message", "out", "q1"), edge("q1", "yes", "d1")},
			[]issue{{sevWarning, "nodes/d1/inputs/message", "maybe_nil"}}},
		{"evt.inviter", "member_join", []GraphNode{ban("d1", "evt.inviter")}, []Edge{edge("member_join", "out", "d1")},
			[]issue{{sevWarning, "nodes/d1/inputs/participant", "maybe_nil"}}},
		{"evt.member is always there", "member_join", []GraphNode{ban("d1", "evt.member")}, []Edge{edge("member_join", "out", "d1")}, []issue{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ns := c.nodes
			for i := range ns {
				if ns[i].Kind == nodes.KindDeleteMessage {
					ns[i].Inputs = evtInput("evt.reply_message")
				}
			}

			res := validateSet(mainSet(mainGraph(ns, c.edges...)))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

// research R6: a blueprint variable set only on some paths may be nil where
// another path reaches its reader.
func TestValidateSetWarnsAboutABlueprintVariableSetOnlyOnSomePaths(t *testing.T) {
	cases := []struct {
		name  string
		nodes []GraphNode
		edges []Edge
		want  []issue
	}{
		{"set on every path", []GraphNode{kvExists("k1"), condNode("cd", "kvdb1.value")},
			[]Edge{edge("message", "out", "k1"), edge("k1", "out", "cd")}, []issue{}},
		{"set only behind a condition's yes", []GraphNode{condNode("c0", `evt.message.text == "a"`), kvExists("k1"), condNode("cd", "kvdb1.value")},
			[]Edge{edge("message", "out", "c0"), edge("c0", "yes", "k1"), edge("k1", "out", "cd"), edge("c0", "no", "cd")},
			[]issue{{sevWarning, "nodes/cd/config/expr", "maybe_nil"}}},
		{"set only on one switch branch", []GraphNode{switchNode("s1", "b1", "b2"), kvExists("k1"), condNode("cd", "kvdb1.value")},
			[]Edge{edge("message", "out", "s1"), edge("s1", "b1", "k1"), edge("k1", "out", "cd"), edge("s1", "else", "cd")},
			[]issue{{sevWarning, "nodes/cd/config/expr", "maybe_nil"}}},
		{"set on both branches of a condition", []GraphNode{condNode("c0", `evt.message.text == "a"`), kvExists("k1"), condNode("cd", "kvdb1.value")},
			[]Edge{edge("message", "out", "c0"), edge("c0", "yes", "k1"), edge("c0", "no", "k1"), edge("k1", "out", "cd")}, []issue{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(mainSet(mainGraph(c.nodes, c.edges...)))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

// research R7, FR-037, FR-038: the editor gets each event's quick condition
// boxes in table order with their equivalent expressions, all ticked when the
// node is placed, and the switch's branch limit.
func TestStaticOptionsReportTheQuickItemsAndTheSwitchBranchLimit(t *testing.T) {
	o := StaticOptions()

	got := map[string][]QuickItemOption{}
	for _, e := range o.Events {
		got[e.Event] = e.QuickItems
	}
	want := map[string][]QuickItemOption{
		"message": {
			{Key: "not_admin", Expr: "evt.sender != nil && !evt.sender.is_admin", Default: true},
			{Key: "not_bot", Expr: "evt.sender == nil || !evt.sender.is_bot", Default: true},
			{Key: "not_auto_forward", Expr: "!evt.message.is_automatic_forward", Default: true},
			{Key: "not_edited", Expr: "!evt.message.is_edited", Default: true},
		},
		"member_join": {
			{Key: "not_bot", Expr: "!evt.member.is_bot", Default: true},
			{Key: "not_added_by_admin", Expr: "!evt.member_join.added_by_admin", Default: true},
		},
		"join_request": {},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("quick items =\n  %+v\nwant\n  %+v", got, want)
	}
	if o.Limits.SwitchBranches != 20 {
		t.Errorf("switch_branches = %d, want 20", o.Limits.SwitchBranches)
	}
}

// Step ⑦ adds no maybe_nil hint at an input that already has an error: the
// reference has to be fixed first, and the hint would be about the wrong one.
func TestValidateSetGivesNoMaybeNilHintWhereTheInputAlreadyHasAnError(t *testing.T) {
	d := del("d1", "a1")
	d.Inputs = evtInput("evt.sender")
	cases := []struct {
		name string
		node GraphNode
		want []issue
	}{
		{"evt.sender where a message goes", d, []issue{{sevError, "nodes/d1/inputs/message", "ref_type"}}},
		{"evt.reply_message where a participant goes", ban("d1", "evt.reply_message"), []issue{{sevError, "nodes/d1/inputs/participant", "ref_type"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(mainSet(mainGraph([]GraphNode{c.node}, edge("message", "out", "d1"))))

			assertIssues(t, "main issues", issuesOf(res, "main"), c.want)
		})
	}
}

// recordOf is a record node whose subject input is path; "" leaves the subject empty.
func recordOf(id, path string) GraphNode {
	n := record(id)
	if path != "" {
		n.Inputs = map[string]nodes.Input{"subject": refIn(path)}
	}
	return n
}

var recordSubjectErr = func(id string) []issue {
	return []issue{{sevError, "nodes/" + id + "/inputs/subject", "record_subject"}}
}

// FR-103, graph.md §2: a record node's subject is evt, evt.message,
// evt.reply_message (message event only) or empty; anything else is a
// structural error.
func TestValidateSetChecksTheRecordSubjectOnTheMainBlueprint(t *testing.T) {
	cases := []struct {
		name, event, subject string
		want                 []issue
	}{
		{"empty", "message", "", []issue{}},
		{"evt", "message", "evt", []issue{}},
		{"evt.message", "message", "evt.message", []issue{}},
		{"evt.reply_message on a message line", "message", "evt.reply_message", []issue{}},
		{"evt.sender", "message", "evt.sender", recordSubjectErr("r1")},
		{"evt on a member join line", "member_join", "evt", []issue{}},
		{"G9 evt.reply_message on a member join line", "member_join", "evt.reply_message", recordSubjectErr("r1")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := mainGraph([]GraphNode{recordOf("r1", c.subject)}, edge(c.event, "out", "r1"))

			res := validateSet(mainSet(g))

			assertChecked(t, res, map[string][]issue{"main": c.want})
		})
	}
}

// G8: inside a sub blueprint a plain input is not a subject, even a message
// one; the subjects the main blueprint takes are fine there.
func TestValidateSetChecksTheRecordSubjectInASubBlueprint(t *testing.T) {
	const inputs = `[{"id":"i_m","name":"m","type":"message","required":true}]`
	cases := []struct {
		name, subject string
		want          []issue
	}{
		{"G8 a message plain input", "input.m", recordSubjectErr("r1")},
		{"evt", "evt", []issue{}},
		{"evt.reply_message", "evt.reply_message", []issue{}},
		{"empty", "", []issue{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := subGraphOf("message", inputs, []GraphNode{recordOf("r1", c.subject)}, edge("st", "out", "r1"))

			res := validateSet(callSet("message", map[string]nodes.Input{"i_m": refIn("evt.message")}, g))

			assertChecked(t, res, map[string][]issue{"main": {}, subKey: c.want})
		})
	}
}

// graph.md §3: the one-record-node limit is gone; the main blueprint and a sub
// blueprint each take several, each with its own subject.
func TestValidateSetTakesSeveralRecordNodesInTheMainAndASubBlueprint(t *testing.T) {
	sub := subGraphOf("message", `[]`, []GraphNode{recordOf("r1", "evt"), recordOf("r2", "evt.reply_message")},
		edge("st", "out", "r1"), edge("r1", "out", "r2"))
	main := mainGraph([]GraphNode{recordOf("r1", ""), callNode("c1", subKey, nil), recordOf("r2", "evt.reply_message")},
		edge("message", "out", "r1"), edge("r1", "out", "c1"), edge("c1", "out", "r2"))

	res := validateSet(withSub(mainSet(main), subKey, sub))

	assertChecked(t, res, map[string][]issue{"main": {}, subKey: {}})
}

func labelsUnrecordedW(id string) issue { return issue{sevWarning, "nodes/" + id, "labels_unrecorded"} }

// labelsSub is a sub blueprint st → l1, adding a label and recording nothing.
func labelsSub() Graph {
	return subGraphOf("message", `[]`, []GraphNode{labels("l1")}, edge("st", "out", "l1"))
}

// recordSub is a sub blueprint st → r1, a record node and nothing else.
func recordSub() Graph {
	return subGraphOf("message", `[]`, []GraphNode{record("r1")}, edge("st", "out", "r1"))
}

// graph.md ⑩ labels_unrecorded looks at the whole path: a record node in a sub blueprint the main blueprint
// calls keeps the main blueprint's labels.
func TestValidateSetKeepsLabelsRecordedInACalledSubBlueprint(t *testing.T) {
	main := mainGraph([]GraphNode{labels("l1"), callNode("c1", subKey, nil)}, edge("message", "out", "l1"), edge("l1", "out", "c1"))

	res := validateSet(withSub(mainSet(main), subKey, recordSub()))

	assertChecked(t, res, map[string][]issue{"main": {}, subKey: {}})
}

// With no record node in the main blueprint nor in what it calls, every add-labels node is hinted, one each:
// the main blueprint's two and the checked sub blueprint's.
func TestValidateSetHintsEveryAddLabelsNodeWhenNothingOnThePathRecords(t *testing.T) {
	main := mainGraph([]GraphNode{labels("l1"), labels("l2"), callNode("c1", subKey, nil)},
		edge("message", "out", "l1"), edge("l1", "out", "l2"), edge("l2", "out", "c1"))

	res := validateSet(withSub(mainSet(main), subKey, labelsSub()))

	assertChecked(t, res, map[string][]issue{
		"main": {labelsUnrecordedW("l1"), labelsUnrecordedW("l2")},
		subKey: {labelsUnrecordedW("l1")},
	})
}

// A record node in a sub blueprint nothing calls is never walked, so it keeps no labels.
func TestValidateSetIgnoresARecordNodeInAnUncalledSubBlueprint(t *testing.T) {
	const other = "kother1"
	main := mainGraph([]GraphNode{labels("l1"), callNode("c1", subKey, nil)}, edge("message", "out", "l1"), edge("l1", "out", "c1"))
	s := withSub(withSub(mainSet(main), subKey, labelsSub()), other, recordSub())

	res := validateSet(s)

	assertChecked(t, res, map[string][]issue{
		"main": {labelsUnrecordedW("l1")},
		subKey: {labelsUnrecordedW("l1")},
		other:  {uncalledW},
	})
}

// Committing only a sub blueprint: the check covers the main blueprint (always checked) and the changed sub
// blueprint, and reads the record nodes of every blueprint in the set, changed or not. An unchanged called
// sub blueprint with a record node keeps the labels; without it both checked blueprints are hinted, and the
// unchanged sub blueprint, not checked, is not.
func TestValidateSetLooksAtUnchangedBlueprintsForRecordNodes(t *testing.T) {
	const kept = "kkept01"
	main := mainGraph([]GraphNode{labels("l1"), callNode("c1", subKey, nil), callNode("c2", kept, nil)},
		edge("message", "out", "l1"), edge("l1", "out", "c1"), edge("c1", "out", "c2"))
	cases := []struct {
		name string
		kept Graph
		want map[string][]issue
	}{
		{"the unchanged sub blueprint records", recordSub(), map[string][]issue{"main": {}, subKey: {}}},
		{"the unchanged sub blueprint only adds labels", labelsSub(), map[string][]issue{
			"main": {labelsUnrecordedW("l1")}, subKey: {labelsUnrecordedW("l1")},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := asUnchanged(withSub(asUnchanged(withSub(mainSet(main), subKey, labelsSub()), "main", 1), kept, c.kept), kept, 2)

			res := validateSet(s)

			assertChecked(t, res, c.want)
		})
	}
}

// folderSet is a clean main blueprint with the folder table folders.
func folderSet(folders map[string]string) Set {
	s := mainSet(mainGraph(nil))
	s.Folders = folders
	return s
}

func folderErr(loc, code string) issue { return issue{sevError, loc, code} }

// data-model §6「蓝图名 1–32 字符、同一提交里唯一；文件夹名同」: a folder name is 1–32 characters, counted in runes;
// its issues belong to no blueprint and come with the main blueprint's (T137).
func TestValidateSetChecksTheLengthOfAFolderName(t *testing.T) {
	cases := []struct {
		name, folder string
		want         []issue
	}{
		{"one character", "a", []issue{}},
		{"32 characters", strings.Repeat("文", 32), []issue{}},
		{"33 characters", strings.Repeat("文", 33), []issue{folderErr("folders/f1/name", "too_long")}},
		{"empty", "", []issue{folderErr("folders/f1/name", "required")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(folderSet(map[string]string{"f1": c.folder}))

			assertChecked(t, res, map[string][]issue{"main": c.want})
		})
	}
}

// T137: a folder name follows the blueprint name rules beyond the length too: no whitespace, no control characters.
func TestValidateSetRejectsWhitespaceAndControlCharactersInAFolderName(t *testing.T) {
	for _, name := range []string{"反 垃圾", " 反垃圾", "反垃圾\t", "反\u0007垃圾"} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			res := validateSet(folderSet(map[string]string{"f1": name}))

			assertChecked(t, res, map[string][]issue{"main": {folderErr("folders/f1/name", "invalid_chars")}})
		})
	}
}

// Folder names are unique in one set; of the folders sharing a name, the first key in sorted (string) order
// keeps it and every later one is reported — "f10" sorts before "f2". A folder may share a blueprint's name.
func TestValidateSetReportsEveryLaterFolderOfADuplicatedName(t *testing.T) {
	s := folderSet(map[string]string{"f2": "反垃圾", "f10": "反垃圾", "f3": "反垃圾", "f4": "欢迎", "f5": "主蓝图"})

	res := validateSet(s)

	assertChecked(t, res, map[string][]issue{"main": {
		folderErr("folders/f2/name", "dup_name"),
		folderErr("folders/f3/name", "dup_name"),
	}})
}

// T137: a folder key is like a blueprint key, ^[A-Za-z0-9_-]{1,16}$; a bad key is reported at the folder and its
// name is not looked at. Each case shares its name with folder a0, which sorts first: a good key is then reported
// as a duplicate, a bad one only for its key.
func TestValidateSetRejectsABadFolderKey(t *testing.T) {
	k16, k17 := strings.Repeat("k", 16), strings.Repeat("k", 17)
	cases := []struct {
		key  string
		want []issue
	}{
		{"f_1-A", []issue{folderErr("folders/f_1-A/name", "dup_name")}},
		{k16, []issue{folderErr("folders/"+k16+"/name", "dup_name")}},
		{k17, []issue{folderErr("folders/"+k17, "invalid_chars")}},
		{"f 1", []issue{folderErr("folders/f 1", "invalid_chars")}},
		{"文件夹", []issue{folderErr("folders/文件夹", "invalid_chars")}},
	}
	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			res := validateSet(folderSet(map[string]string{"a0": "反垃圾", c.key: "反垃圾"}))

			assertChecked(t, res, map[string][]issue{"main": c.want})
		})
	}
}

// T137: at most 20 folders (MaxFolders); the 21st is reported on the folder table.
func TestValidateSetAllowsTwentyFolders(t *testing.T) {
	folders := func(n int) map[string]string {
		out := map[string]string{}
		for i := range n {
			out[fmt.Sprintf("f%02d", i)] = fmt.Sprintf("文件夹%02d", i)
		}
		return out
	}

	assertChecked(t, validateSet(folderSet(folders(20))), map[string][]issue{"main": {}})
	assertChecked(t, validateSet(folderSet(folders(21))), map[string][]issue{"main": {folderErr("folders", "too_many")}})
}

// graph.md「范围：改过的蓝图 + 主蓝图」: committing only a sub blueprint still checks the folder table, on the main
// blueprint's result; the sub blueprint's own result has none of it.
func TestValidateSetReportsFolderIssuesOnTheMainBlueprintWhenOnlyASubChanged(t *testing.T) {
	s := asUnchanged(withSub(folderSet(map[string]string{"f1": "", "f2": "欢迎"}), subKey, subGraph()), "main", 1)
	b := s.Blueprints[subKey]
	b.Folder = "f2"
	s.Blueprints[subKey] = b

	res := validateSet(s)

	assertChecked(t, res, map[string][]issue{
		"main": {folderErr("folders/f1/name", "required")},
		subKey: {uncalledW},
	})
}

// impl-notes「US7 裁定」: a VersionID only says the graph is unchanged; an unchanged sub blueprint's name and
// folder are still checked (a commit reuses the version when only they changed). Control: the same blueprint
// with a good name in an existing folder has no result at all.
func TestValidateSetChecksTheNameAndFolderOfAnUnchangedSubBlueprint(t *testing.T) {
	set := func(name, folder string) Set {
		s := asUnchanged(withSub(folderSet(map[string]string{"f1": "反垃圾"}), subKey, subGraph()), subKey, 7)
		b := s.Blueprints[subKey]
		b.Name, b.Folder = name, folder
		s.Blueprints[subKey] = b
		return s
	}

	assertChecked(t, validateSet(set(strings.Repeat("名", 33), "f9")), map[string][]issue{
		"main": {},
		subKey: {{sevError, "folder", "folder_missing"}, {sevError, "name", "too_long"}, uncalledW},
	})
	assertChecked(t, validateSet(set("广告检测", "f1")), map[string][]issue{"main": {}})
}

// A duplicated blueprint name goes to the later key even when that blueprint is unchanged and has no result
// of its own; the earlier, changed one keeps the name.
func TestValidateSetGivesDupNameToAnUnchangedSubBlueprint(t *testing.T) {
	s := folderSet(map[string]string{})
	s.Blueprints["ka"] = SetBlueprint{Name: "广告检测", Graph: subGraph()}
	s = asUnchanged(withSub(s, "kb", subGraph()), "kb", 7)
	b := s.Blueprints["kb"]
	b.Name = "广告检测"
	s.Blueprints["kb"] = b

	assertChecked(t, validateSet(s), map[string][]issue{
		"main": {},
		"ka":   {uncalledW},
		"kb":   {{sevError, "name", "dup_name"}, uncalledW},
	})
}

// decision is a decision node with one yes/no question on a line of event, its LLM upstream a platform one
// and its material the event (evt.message, evt.member_join, evt.join_request).
func decision(id, event string) GraphNode {
	cfg, err := json.Marshal(map[string]any{
		"llm_upstream": map[string]any{"kind": nodes.UpstreamPlatform, "id": 7},
		"model":        map[string]any{"preset_id": 8},
		"questions":    []any{map[string]any{"name": "q", "type": "yes_no", "instructions": "广告?", "options": []any{}}},
		"blocks":       nodes.DefaultBlocks(event),
	})
	if err != nil {
		panic(err)
	}
	return GraphNode{ID: id, Kind: nodes.KindDecision, Name: id, Ref: id, Config: cfg,
		Inputs: map[string]nodes.Input{"material": {Ref: "evt." + event}}}
}

func unfilteredW(id string) issue { return issue{sevWarning, "nodes/" + id, "decision_unfiltered"} }

// T154 (plan「风险」1): every admin and bot message and every edit enters the main blueprint, so a decision
// an event source reaches with no condition, quick condition or switch on the way is a warning at the
// decision. The search stops at the first decision of a path and does not go into called sub blueprints.
func TestValidateSetWarnsAboutADecisionNoJudgmentStandsBefore(t *testing.T) {
	sub := subGraphOf("message", "[]", []GraphNode{labels("x1")}, edge("st", "out", "x1"))
	cases := []struct {
		name  string
		nodes []GraphNode
		edges []Edge
		want  []issue
	}{
		{"straight from the message source",
			[]GraphNode{decision("d1", "message")},
			[]Edge{edge("message", "out", "d1")},
			[]issue{unfilteredW("d1")}},
		{"after labels, a KV write and a call",
			[]GraphNode{labels("l1"), kvNode("k1", "hits"), callNode("call1", subKey, nil), decision("d1", "message")},
			[]Edge{edge("message", "out", "l1"), edge("l1", "out", "k1"), edge("k1", "out", "call1"), edge("call1", "out", "d1")},
			[]issue{unfilteredW("d1")}},
		{"forked by a call to two decisions",
			[]GraphNode{callNode("call1", subKey, nil), decision("d1", "message"), decision("d2", "message")},
			[]Edge{edge("message", "out", "call1"), edge("call1", "out", "d1"), edge("call1", "failed", "d2")},
			[]issue{unfilteredW("d1"), unfilteredW("d2")}},
		{"one path judged, the other not",
			[]GraphNode{callNode("call1", subKey, nil), condNode("c1", `evt.message.text == "a"`), decision("d1", "message")},
			[]Edge{edge("message", "out", "call1"), edge("call1", "out", "c1"), edge("c1", "yes", "d1"), edge("call1", "failed", "d1")},
			[]issue{unfilteredW("d1")}},
		{"after a condition on both outputs",
			[]GraphNode{condNode("c1", `evt.message.text == "a"`), decision("d1", "message"), decision("d2", "message")},
			[]Edge{edge("message", "out", "c1"), edge("c1", "yes", "d1"), edge("c1", "no", "d2")},
			[]issue{}},
		{"after a quick condition",
			[]GraphNode{quickNode("q1", allQuick), decision("d1", "message"), decision("d2", "message")},
			[]Edge{edge("message", "out", "q1"), edge("q1", "yes", "d1"), edge("q1", "no", "d2")},
			[]issue{}},
		{"after a switch, on a branch and on else",
			[]GraphNode{switchNode("sw1", "b1"), decision("d1", "message"), decision("d2", "message")},
			[]Edge{edge("message", "out", "sw1"), edge("sw1", "b1", "d1"), edge("sw1", "else", "d2")},
			[]issue{}},
		{"judged then other nodes",
			[]GraphNode{quickNode("q1", allQuick), labels("l1"), callNode("call1", subKey, nil), decision("d1", "message")},
			[]Edge{edge("message", "out", "q1"), edge("q1", "yes", "l1"), edge("l1", "out", "call1"), edge("call1", "out", "d1")},
			[]issue{}},
		{"no event source reaches it",
			[]GraphNode{decision("d1", "message")},
			[]Edge{},
			[]issue{}},
		{"a decision after a decision",
			[]GraphNode{decision("d1", "message"), decision("d2", "message")},
			[]Edge{edge("message", "out", "d1"), edge("d1", "out", "d2")},
			[]issue{unfilteredW("d1")}},
		{"on the member join and join request lines",
			[]GraphNode{decision("d1", "member_join"), decision("d2", "join_request")},
			[]Edge{edge("member_join", "out", "d1"), edge("join_request", "out", "d2")},
			[]issue{unfilteredW("d1"), unfilteredW("d2")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := validateSet(withSub(mainSet(mainGraph(c.nodes, c.edges...)), subKey, sub))
			assertIssues(t, "main errors", errorsOf(res, "main"), []issue{})
			assertIssues(t, "decision_unfiltered", issuesWithCode(res, "main", "decision_unfiltered"), c.want)
		})
	}
}

// Two event sources reaching one decision give one warning; the lines meeting is the error it always is.
func TestValidateSetWarnsOnceAboutADecisionTwoEventSourcesReach(t *testing.T) {
	g := mainGraph([]GraphNode{decision("d1", "message")}, edge("message", "out", "d1"), edge("member_join", "out", "d1"))
	res := validateSet(mainSet(g))
	assertIssues(t, "decision_unfiltered", issuesWithCode(res, "main", "decision_unfiltered"), []issue{unfilteredW("d1")})
	assertIssues(t, "event_mixed", issuesWithCode(res, "main", "event_mixed"), []issue{{sevError, "edges/member_join/out", "event_mixed"}})
}

// A sub blueprint has no event source: a decision right after its start node is not warned about, and
// neither is the call of it straight from the message source, since the search does not enter callees.
func TestValidateSetDoesNotWarnAboutADecisionInASubBlueprint(t *testing.T) {
	sub := subGraphOf("message", "[]", []GraphNode{decision("d1", "message")}, edge("st", "out", "d1"))
	res := validateSet(callSet("message", nil, sub))
	assertChecked(t, res, map[string][]issue{"main": {}, subKey: {}})
}

// The warning does not stop a commit: it is the blueprint's only issue and the check has no error.
func TestValidateSetDecisionUnfilteredIsOnlyAWarning(t *testing.T) {
	res := validateSet(mainSet(mainGraph([]GraphNode{decision("d1", "message"), record("r1")}, edge("message", "out", "d1"), edge("d1", "out", "r1"))))
	assertChecked(t, res, map[string][]issue{"main": {unfilteredW("d1")}})
	if res.HasErrors() {
		t.Fatalf("HasErrors() = true, want false")
	}
}

// kvNode is a KV write node incrementing key, with ref kvdb1.
func kvNode(id, key string) GraphNode {
	cfg, err := json.Marshal(map[string]any{"op": "incr", "key": key, "max_wait": nodes.KVMaxWaitMin})
	if err != nil {
		panic(err)
	}
	return GraphNode{ID: id, Kind: nodes.KindKVWrite, Name: id, Ref: "kvdb1", Config: cfg}
}

// An event source outside the three fixed IDs is not an entry (entry_dup): no event comes through it,
// so the decision after it is unreachable, not unfiltered.
func TestValidateSetDoesNotWarnAboutADecisionAfterAStrayEventSource(t *testing.T) {
	g := mainGraph([]GraphNode{source("spam"), decision("d1", "message")}, edge("spam", "out", "d1"))
	res := validateSet(mainSet(g))
	assertIssues(t, "decision_unfiltered", issuesWithCode(res, "main", "decision_unfiltered"), []issue{})
	assertIssues(t, "entry_dup", issuesWithCode(res, "main", "entry_dup"), []issue{{sevError, "nodes/spam", "entry_dup"}})
	assertIssues(t, "unreachable", issuesWithCode(res, "main", "unreachable"), []issue{{sevWarning, "nodes/d1", "unreachable"}})
}
