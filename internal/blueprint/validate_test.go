package blueprint

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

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
