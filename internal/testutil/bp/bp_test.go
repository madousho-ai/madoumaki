package bp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

func compact(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(s)); err != nil {
		t.Fatalf("bad expected JSON: %v\n%s", err, s)
	}
	return b.String()
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func ptr[T any](v T) *T { return &v }

func panicOf(f func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	f()
	return ""
}

func validateMain(t *testing.T, g blueprint.Graph) blueprint.BlueprintResult {
	t.Helper()
	set := blueprint.Set{Folders: map[string]string{}, Blueprints: map[string]blueprint.SetBlueprint{
		blueprint.MainKey: {Name: blueprint.DefaultMainName, Graph: g},
	}}
	res := blueprint.ValidateSet(context.Background(), set, blueprint.ValidateOptions{})
	if res.Err != nil {
		t.Fatalf("ValidateSet: %v", res.Err)
	}
	return res.Blueprints[blueprint.MainKey]
}

const sources = `
	{"id":"message","kind":"event_source","ref":"","pos":[0,0],
	 "config":{"enrich":{"images":false,"personal_channel":false,"public_pages":false,"references":false}}},
	{"id":"member_join","kind":"event_source","ref":"","pos":[0,160],
	 "config":{"enrich":{"personal_channel":false,"public_pages":false,"references":false}}},
	{"id":"join_request","kind":"event_source","ref":"","pos":[0,320],
	 "config":{"enrich":{"personal_channel":false,"public_pages":false,"references":false}}}`

func TestChainBuildsMainBlueprintWithThreeSourcesAndLineFromItsEventSource(t *testing.T) {
	got := string(JSON(Chain(MemberJoin, Ban(), Record())))
	want := compact(t, `{"schema":4,"nodes":[`+sources+`,
		{"id":"a1","kind":"ban","name":"a1","ref":"a1","pos":[240,0],"config":{},
		 "inputs":{"participant":{"ref":"evt.member"}}},
		{"id":"r1","kind":"record_sink","name":"r1","ref":"r1","pos":[480,0],"config":{"image_storage":"metadata"}}
	],"edges":[
		{"from":"member_join","port":"out","to":"a1"},
		{"from":"a1","port":"out","to":"r1"}
	]}`)
	if got != want {
		t.Errorf("graph\n got %s\nwant %s", got, want)
	}
}

func TestChainWithNoNodesIsTheEmptyMainBlueprint(t *testing.T) {
	got := string(JSON(Chain(Message)))
	want := compact(t, `{"schema":4,"nodes":[`+sources+`],"edges":[]}`)
	if got != want {
		t.Errorf("graph\n got %s\nwant %s", got, want)
	}
}

func TestMainWiresOneLinePerEventWithForkAndJoin(t *testing.T) {
	g := Main(
		On(Message, Condition(`evt.message.text == "x"`).Else(Join("r1")), Delete(), Record()),
		On(MemberJoin, Ban()),
		On(JoinRequest, Approve()),
	)
	got := string(JSON(g))
	want := compact(t, `{"schema":4,"nodes":[`+sources+`,
		{"id":"c1","kind":"condition","name":"c1","ref":"c1","pos":[240,0],"config":{"expr":"evt.message.text == \"x\""}},
		{"id":"a1","kind":"delete_message","name":"a1","ref":"a1","pos":[480,0],"config":{},
		 "inputs":{"message":{"ref":"evt.message"}}},
		{"id":"r1","kind":"record_sink","name":"r1","ref":"r1","pos":[720,0],"config":{"image_storage":"metadata"}},
		{"id":"a2","kind":"ban","name":"a2","ref":"a2","pos":[240,320],"config":{},
		 "inputs":{"participant":{"ref":"evt.member"}}},
		{"id":"a3","kind":"approve_join_request","name":"a3","ref":"a3","pos":[240,480],"config":{},
		 "inputs":{"join_request":{"ref":"evt.join_request"}}}
	],"edges":[
		{"from":"message","port":"out","to":"c1"},
		{"from":"c1","port":"no","to":"r1"},
		{"from":"c1","port":"yes","to":"a1"},
		{"from":"a1","port":"out","to":"r1"},
		{"from":"member_join","port":"out","to":"a2"},
		{"from":"join_request","port":"out","to":"a3"}
	]}`)
	if got != want {
		t.Errorf("graph\n got %s\nwant %s", got, want)
	}
}

func TestElseBranchNodesGoOnTheNoPortAndTheChainContinuesOnYes(t *testing.T) {
	g := Chain(Message,
		Condition("true").Else(AddLabels("no"), Condition("false").Else(Delete())),
		AddLabels("yes"),
	)
	got := mustJSON(t, g.Edges)
	want := compact(t, `[
		{"from":"message","port":"out","to":"c1"},
		{"from":"c1","port":"no","to":"l1"},
		{"from":"l1","port":"out","to":"c2"},
		{"from":"c2","port":"no","to":"a1"},
		{"from":"c1","port":"yes","to":"l2"}
	]`)
	if got != want {
		t.Errorf("edges\n got %s\nwant %s", got, want)
	}
	var pos []string
	for _, n := range g.Nodes[3:] {
		pos = append(pos, fmt.Sprintf("%s@%v", n.ID, n.Pos))
	}
	if got, want := fmt.Sprint(pos), "[c1@[240 0] l1@[480 160] c2@[720 160] a1@[960 320] l2@[480 0]]"; got != want {
		t.Errorf("positions = %s, want %s", got, want)
	}
}

func TestLooseLineHasNoEdgeFromAnySource(t *testing.T) {
	g := Main(On(Message, Record()), Loose(AddLabels("x"), Delete()))
	if got, want := mustJSON(t, g.Edges), compact(t, `[
		{"from":"message","port":"out","to":"r1"},
		{"from":"l1","port":"out","to":"a1"}
	]`); got != want {
		t.Errorf("edges\n got %s\nwant %s", got, want)
	}
	r := validateMain(t, g)
	if got, want := mustJSON(t, r.Errors), `[]`; got != want {
		t.Errorf("errors = %s, want %s", got, want)
	}
	if got, want := mustJSON(t, r.Warnings), compact(t, `[
		{"Location":"nodes/l1","Code":"unreachable"},
		{"Location":"nodes/a1","Code":"unreachable"}
	]`); got != want {
		t.Errorf("warnings = %s, want %s", got, want)
	}
}

func TestConfiguredSourceKeepsItsFixedIDAndEnrich(t *testing.T) {
	got := mustJSON(t, ChainFrom(MessageSource().Enrich("images", "references"), Record()).Nodes[:2])
	want := compact(t, `[
		{"id":"message","kind":"event_source","ref":"","pos":[0,0],
		 "config":{"enrich":{"images":true,"personal_channel":false,"public_pages":false,"references":true}}},
		{"id":"member_join","kind":"event_source","ref":"","pos":[0,160],
		 "config":{"enrich":{"personal_channel":false,"public_pages":false,"references":false}}}
	]`)
	if got != want {
		t.Errorf("sources\n got %s\nwant %s", got, want)
	}
	viaMain := string(JSON(Main(From(MessageSource().Enrich("images", "references"), Record()))))
	if viaChain := string(JSON(ChainFrom(MessageSource().Enrich("images", "references"), Record()))); viaMain != viaChain {
		t.Errorf("Main(From(...)) = %s, ChainFrom = %s", viaMain, viaChain)
	}
}

func TestDefaultInputsFollowThePrefillTable(t *testing.T) {
	up := Platform(7, 8)
	cases := []struct {
		name  string
		event string
		node  Node
		want  string
	}{
		{"decision on message", Message, Decision(up, YesNo("q", "q")), `{"material":{"ref":"evt.message"}}`},
		{"decision on member_join", MemberJoin, Decision(up, YesNo("q", "q")), `{"material":{"ref":"evt.member_join"}}`},
		{"decision on join_request", JoinRequest, Decision(up, YesNo("q", "q")), `{"material":{"ref":"evt.join_request"}}`},
		{"delete on message", Message, Delete(), `{"message":{"ref":"evt.message"}}`},
		{"delete on member_join", MemberJoin, Delete(), `{"message":{"ref":"evt.message"}}`},
		{"ban on message", Message, Ban(), `{"participant":{"ref":"evt.sender"}}`},
		{"kick on message", Message, Kick(), `{"participant":{"ref":"evt.sender"}}`},
		{"mute on message", Message, Mute(60), `{"participant":{"ref":"evt.sender"}}`},
		{"ban on member_join", MemberJoin, Ban(), `{"participant":{"ref":"evt.member"}}`},
		{"kick on member_join", MemberJoin, Kick(), `{"participant":{"ref":"evt.member"}}`},
		{"mute on member_join", MemberJoin, Mute(60), `{"participant":{"ref":"evt.member"}}`},
		{"ban on join_request", JoinRequest, Ban(), `null`},
		{"approve on join_request", JoinRequest, Approve(), `{"join_request":{"ref":"evt.join_request"}}`},
		{"decline on join_request", JoinRequest, Decline(), `{"join_request":{"ref":"evt.join_request"}}`},
		{"approve on message", Message, Approve(), `{"join_request":{"ref":"evt.join_request"}}`},
		{"record on message", Message, Record(), `null`},
		{"record on member_join", MemberJoin, Record(), `null`},
		{"send message", Message, SendMessage("hi", 0), `null`},
		{"dm admins", Message, DMAdmins("owner", "hi"), `null`},
		{"condition", Message, Condition("true"), `null`},
		{"add labels", Message, AddLabels("x"), `null`},
		{"kv read", Message, KVRead("get", "k"), `null`},
		{"kv write", Message, KVWrite("set", "k"), `null`},
		{"loose decision", "", Decision(up, YesNo("q", "q")), `null`},
		{"loose delete", "", Delete(), `{"message":{"ref":"evt.message"}}`},
		{"loose ban", "", Ban(), `null`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			line := On(c.event, c.node)
			if c.event == "" {
				line = Loose(c.node)
			}
			g := Main(line)
			if got := mustJSON(t, g.Nodes[3].Inputs); got != c.want {
				t.Errorf("inputs = %s, want %s", got, c.want)
			}
		})
	}
}

func TestDecisionConfigTakesTheBlocksOfItsLinesEvent(t *testing.T) {
	cases := []struct {
		event string
		want  string
	}{
		{Message, `{"blocks":["message","sender"],"llm_upstream":{"id":7,"kind":"platform"},"model":{"preset_id":8},"questions":[{"instructions":"钱","name":"money","options":[],"type":"yes_no"}]}`},
		{MemberJoin, `{"blocks":["member","join"],"llm_upstream":{"id":7,"kind":"platform"},"model":{"preset_id":8},"questions":[{"instructions":"钱","name":"money","options":[],"type":"yes_no"}]}`},
		{JoinRequest, `{"blocks":["member","join_request"],"llm_upstream":{"id":7,"kind":"platform"},"model":{"preset_id":8},"questions":[{"instructions":"钱","name":"money","options":[],"type":"yes_no"}]}`},
	}
	for _, c := range cases {
		t.Run(c.event, func(t *testing.T) {
			g := Chain(c.event, Decision(Platform(7, 8), YesNo("money", "钱")))
			if got := string(g.Nodes[3].Config); got != c.want {
				t.Errorf("config = %s, want %s", got, c.want)
			}
		})
	}
	g := Chain(Message, Decision(Platform(7, 8), YesNo("money", "钱")).Set("blocks", []string{"reply"}))
	if got, want := string(g.Nodes[3].Config), `{"blocks":["reply"],"llm_upstream":{"id":7,"kind":"platform"},"model":{"preset_id":8},"questions":[{"instructions":"钱","name":"money","options":[],"type":"yes_no"}]}`; got != want {
		t.Errorf("config with Set blocks = %s, want %s", got, want)
	}
}

func TestInputAndConstOverrideThePrefill(t *testing.T) {
	up := Platform(7, 8)
	cases := []struct {
		name string
		node Node
		want string
	}{
		{"record subject", Record().Input("subject", "evt.reply_message"), `{"subject":{"ref":"evt.reply_message"}}`},
		{"decision material", Decision(up, YesNo("q", "q")).Input("material", "evt.reply_message"), `{"material":{"ref":"evt.reply_message"}}`},
		{"send message mention", SendMessage("hi", 0).Input("@mention", "evt.sender").Input("@reply", "evt.message"), `{"@mention":{"ref":"evt.sender"},"@reply":{"ref":"evt.message"}}`},
		{"dm admins about", DMAdmins("owner", "hi").Input("@about", "evt.message"), `{"@about":{"ref":"evt.message"}}`},
		{"empty path clears the prefill", Delete().Input("message", ""), `null`},
		{"empty path clears one of several", Kick().Input("participant", "").Input("x", "evt.sender"), `{"x":{"ref":"evt.sender"}}`},
		{"const replaces the prefilled ref", Kick().Const("participant", "x"), `{"participant":{"const":"x"}}`},
		{"const keeps other inputs", Kick().Const("n", 3), `{"n":{"const":3},"participant":{"ref":"evt.sender"}}`},
		{"later input wins over const", Kick().Const("participant", true).Input("participant", "evt.reply_sender"), `{"participant":{"ref":"evt.reply_sender"}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mustJSON(t, Chain(Message, c.node).Nodes[3].Inputs); got != c.want {
				t.Errorf("inputs = %s, want %s", got, c.want)
			}
		})
	}
}

func TestNodeMethodsReturnCopies(t *testing.T) {
	base := Kick()
	_ = base.Input("participant", "evt.reply_sender").Set("x", 1).Ref("k9").Name("踢")
	n := Chain(Message, base).Nodes[3]
	if got, want := mustJSON(t, n), `{"id":"a1","kind":"kick","name":"a1","ref":"a1","pos":[240,0],"config":{},"inputs":{"participant":{"ref":"evt.sender"}}}`; got != want {
		t.Errorf("base node = %s, want %s", got, want)
	}
	src := MessageSource()
	_ = src.Enrich("images")
	if got, want := string(ChainFrom(src).Nodes[0].Config), `{"enrich":{"images":false,"personal_channel":false,"public_pages":false,"references":false}}`; got != want {
		t.Errorf("base source config = %s, want %s", got, want)
	}
}

func TestRefsAreNumberedPerPrefixInBuildOrder(t *testing.T) {
	up := Platform(7, 8)
	g := Main(
		On(Message,
			Decision(up, YesNo("q", "q")),
			Condition("true").Else(Decision(up, YesNo("q", "q")), Record()),
			Decision(up, YesNo("q", "q")),
			KVRead("get", "k"), KVWrite("set", "k"),
			Delete(), SendMessage("hi", 0), DMAdmins("owner", "hi"),
			AddLabels("x"), Record()),
		On(MemberJoin, Kick(), Record()),
	)
	var ids []string
	for _, n := range g.Nodes {
		ids = append(ids, n.ID+"/"+n.Ref+"/"+n.Name)
	}
	want := "[message// member_join// join_request// d1/d1/d1 c1/c1/c1 d2/d2/d2 r1/r1/r1 d3/d3/d3 kvdb1/kvdb1/kvdb1 kvdb2/kvdb2/kvdb2 a1/a1/a1 a2/a2/a2 a3/a3/a3 l1/l1/l1 r2/r2/r2 a4/a4/a4 r3/r3/r3]"
	if got := fmt.Sprint(ids); got != want {
		t.Errorf("id/ref/name\n got %s\nwant %s", got, want)
	}
}

func TestExplicitRefsAreNotTakenByNumbering(t *testing.T) {
	g := Chain(Message, Delete(), Kick().Ref("a1"), Ban(), Record().Name("记录"))
	var ids []string
	for _, n := range g.Nodes[3:] {
		ids = append(ids, n.ID+"/"+n.Ref+"/"+n.Name)
	}
	if got, want := fmt.Sprint(ids), "[a2/a2/a2 a1/a1/a1 a3/a3/a3 r1/r1/记录]"; got != want {
		t.Errorf("id/ref/name = %s, want %s", got, want)
	}
}

func TestSameCallsBuildTheSameGraph(t *testing.T) {
	build := func() string {
		return string(JSON(Main(
			On(Message, Condition("true").Else(Join("r1")), Decision(Platform(1, 2), YesNo("a", "a"), Choice("b", "b", [2]string{"x", "X"}, [2]string{"y", "Y"})), Record()),
			On(JoinRequest, KVWrite("set", "k").Set("value", "v").Set("if", "absent"), Approve()),
		)))
	}
	first := build()
	for range 20 {
		if got := build(); got != first {
			t.Fatalf("second build differs\n got %s\nwant %s", got, first)
		}
	}
}

func TestBuilderRejectsGraphsItCannotExpress(t *testing.T) {
	cases := []struct {
		name  string
		build func()
		want  string
	}{
		{"two lines from one source", func() { Main(On(Message, Delete()), On(Message, Ban())) },
			"bp: two lines from the message event source"},
		{"join not last", func() { Chain(Message, Condition("true").Else(Join("a1"), Delete()), Ban()) },
			`bp: Join("a1") must end its chain`},
		{"join to unknown ref", func() { Chain(Message, Condition("true").Else(Join("zz"))) },
			`bp: Join("zz") names no node`},
		{"else on non-condition", func() { Chain(Message, Delete().Else(Ban())) },
			"bp: Else on a delete_message node"},
		{"enrich on non-source", func() { Record().Enrich("images") },
			"bp: Enrich on a record_sink node"},
		{"source inside a chain", func() { Chain(Message, MessageSource()) },
			"bp: event source inside a chain"},
		{"else on a switch", func() { Chain(Message, Switch(Branch("b1", "", `true`)).Else(Record())) },
			"bp: Else on a switch node; its line continues on else"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := panicOf(c.build); got != c.want {
				t.Errorf("panic = %q, want %q", got, c.want)
			}
		})
	}
}

func TestTypicalGraphsPassValidateSet(t *testing.T) {
	up := Platform(7, 8)
	cases := []struct {
		name     string
		graph    blueprint.Graph
		events   string
		warnings string
	}{
		{"message condition delete record",
			Chain(Message, Condition(`evt.message.text == "x"`), Delete(), Record()),
			`{"a1":"message","c1":"message","join_request":"join_request","member_join":"member_join","message":"message","r1":"message"}`, `[]`},
		{"member join ban", Chain(MemberJoin, Ban()),
			`{"a1":"member_join","join_request":"join_request","member_join":"member_join","message":"message"}`, `[]`},
		{"join request approve", Chain(JoinRequest, Approve()),
			`{"a1":"join_request","join_request":"join_request","member_join":"member_join","message":"message"}`, `[]`},
		{"three lines with decisions, fork and join", Main(
			On(Message, Decision(up, YesNo("q", "q")), Condition(`d1.q.prob > 0.5`).Else(Join("r1")), Mute(60), Kick(), Record()),
			On(MemberJoin, Decision(up, YesNo("q", "q")), Ban(), Record()),
			On(JoinRequest, Decision(up, YesNo("q", "q")), Decline(), Record()),
		), `{"a1":"message","a2":"message","a3":"member_join","a4":"join_request","c1":"message","d1":"message","d2":"member_join","d3":"join_request","join_request":"join_request","member_join":"member_join","message":"message","r1":"message","r2":"member_join","r3":"join_request"}`,
			// research R6: evt.sender is nil for an anonymous admin, and no quick condition with not_admin
			// stands before the mute and kick of the message line. Each line reaches its decision straight
			// from the event source, with no judgment before it (T154).
			`[{"Location":"nodes/a1/inputs/participant","Code":"maybe_nil"},{"Location":"nodes/a2/inputs/participant","Code":"maybe_nil"},` +
				`{"Location":"nodes/d1","Code":"decision_unfiltered"},{"Location":"nodes/d2","Code":"decision_unfiltered"},{"Location":"nodes/d3","Code":"decision_unfiltered"}]`},
		{"send and dm with overridden inputs", Chain(Message,
			SendMessage("{{ evt.sender.name }}", 0).Input("@mention", "evt.sender").Input("@reply", "evt.message"),
			DMAdmins("owner", "看看").Input("@about", "evt.message"),
			Record().Input("subject", "evt.reply_message"),
		), `{"a1":"message","a2":"message","join_request":"join_request","member_join":"member_join","message":"message","r1":"message"}`, `[]`},
		{"quick condition on message with else", Chain(Message, Quick().Else(Record()), Delete(), Record()),
			`{"a1":"message","join_request":"join_request","member_join":"member_join","message":"message","q1":"message","r1":"message","r2":"message"}`, `[]`},
		{"quick condition on member join", Chain(MemberJoin, Quick(), Kick()),
			`{"a1":"member_join","join_request":"join_request","member_join":"member_join","message":"message","q1":"member_join"}`, `[]`},
		{"switch with branches and else", Chain(Message,
			Switch(Branch("help", "/help", `evt.message.text == "/help"`, Delete()), Branch("rep", "", `evt.message.text startsWith "/report"`, AddLabels("r"))),
			Record()),
			`{"a1":"message","join_request":"join_request","l1":"message","member_join":"member_join","message":"message","r1":"message","sw1":"message"}`, `[]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := validateMain(t, c.graph)
			if got := mustJSON(t, r.Errors); got != `[]` {
				t.Errorf("errors = %s, want []", got)
			}
			if got := mustJSON(t, r.Warnings); got != c.warnings {
				t.Errorf("warnings\n got %s\nwant %s", got, c.warnings)
			}
			if got := mustJSON(t, r.NodeEvents); got != c.events {
				t.Errorf("node events\n got %s\nwant %s", got, c.events)
			}
		})
	}
}

func TestPrefilledInputOnTheWrongEventIsAStructuralError(t *testing.T) {
	r := validateMain(t, Chain(MemberJoin, Delete()))
	if got, want := mustJSON(t, r.Errors), `[{"Field":"nodes/a1/inputs/message","Code":"ref_unknown","param":"evt.message"}]`; got != want {
		t.Errorf("errors = %s, want %s", got, want)
	}
}

func TestBodyIsTheWireShapeOfAnUnchangedWorkspace(t *testing.T) {
	head := int64(7)
	cases := []struct {
		name string
		w    Workspace
		want string
	}{
		{"before the first commit", Body(nil), `{"base":null,"blueprints":{},"deleted":[],"folders":{}}`},
		{"on top of a commit", Body(&head), `{"base":7,"blueprints":{},"deleted":[],"folders":{}}`},
		{"main replaced", Body(&head).WithMain(Chain(Message)),
			`{"base":7,"blueprints":{"main":{"name":"主蓝图","folder":null,"graph":` + string(JSON(Chain(Message))) + `}},"deleted":[],"folders":{}}`},
		{"folder added", Body(nil).WithFolder("f1", "反垃圾").WithFolder("f2", "欢迎"),
			`{"base":null,"blueprints":{},"deleted":[],"folders":{"f1":"反垃圾","f2":"欢迎"}}`},
		{"blueprint in a folder with a description", Body(nil).WithBlueprint("k1", WorkspaceBlueprint{Name: "广告", Folder: ptr("f1"), Graph: blueprint.Graph{Schema: 4, Nodes: []blueprint.GraphNode{}, Edges: []blueprint.Edge{}}, Description: ptr("说明")}),
			`{"base":null,"blueprints":{"k1":{"name":"广告","folder":"f1","graph":{"schema":4,"nodes":[],"edges":[]},"description":"说明"}},"deleted":[],"folders":{}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mustJSON(t, c.w); got != c.want {
				t.Errorf("body\n got %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestWorkspaceMethodsReturnCopies(t *testing.T) {
	base := Body(nil).WithFolder("f1", "反垃圾")
	_ = base.WithMain(Chain(Message))
	_ = base.WithFolder("f2", "欢迎")
	_ = base.WithBlueprint("k1", WorkspaceBlueprint{Name: "x"})
	_ = base.WithMessage("m")
	_ = base.DryRun(map[string]any{"record_id": 1})
	if got, want := mustJSON(t, base), `{"base":null,"blueprints":{},"deleted":[],"folders":{"f1":"反垃圾"}}`; got != want {
		t.Errorf("base workspace = %s, want %s", got, want)
	}
}

func TestCommitAndDryRunBodiesCarryTheWorkspaceInline(t *testing.T) {
	head := int64(3)
	w := Body(&head)
	if got, want := mustJSON(t, w.WithMessage("第一次")), `{"base":3,"blueprints":{},"deleted":[],"folders":{},"message":"第一次"}`; got != want {
		t.Errorf("commit body = %s, want %s", got, want)
	}
	if got, want := mustJSON(t, w.WithMessage("")), `{"base":3,"blueprints":{},"deleted":[],"folders":{},"message":""}`; got != want {
		t.Errorf("commit body without message = %s, want %s", got, want)
	}
	if got, want := mustJSON(t, w.DryRun(map[string]any{"record_id": 9})), `{"base":3,"blueprints":{},"deleted":[],"folders":{},"target":"main","sample":{"record_id":9}}`; got != want {
		t.Errorf("dry run body = %s, want %s", got, want)
	}
	d := w.DryRun(map[string]any{"record_id": 9})
	d.Images = [][]byte{{1, 2}}
	if got, want := mustJSON(t, d), `{"base":3,"blueprints":{},"deleted":[],"folders":{},"target":"main","sample":{"record_id":9},"images":["AQI="]}`; got != want {
		t.Errorf("dry run body with images = %s, want %s", got, want)
	}
}

func TestServiceBodyIsTheWorkspaceTheBlueprintServiceTakes(t *testing.T) {
	head := int64(7)
	g := Chain(Message, Record())
	w := Body(&head).WithFolder("f1", "反垃圾").WithMain(g).
		WithBlueprint("k1", WorkspaceBlueprint{Name: "广告", Folder: ptr("f1"), Graph: g, Description: ptr("说明")})
	got := w.service()
	want := blueprint.WorkspaceBody{
		Base: &head,
		Blueprints: map[string]blueprint.WorkspaceBlueprint{
			"main": {Name: "主蓝图", Graph: g},
			"k1":   {Name: "广告", Folder: "f1", Graph: g, Description: ptr("说明")},
		},
		Deleted: []string{},
		Folders: map[string]string{"f1": "反垃圾"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("service body\n got %+v\nwant %+v", got, want)
	}
}

func TestSetPutsTheMainBlueprintIntoTheHeadsWorkspace(t *testing.T) {
	head := int64(7)
	g := Chain(Message, Record())
	onHead := Body(&head).WithFolder("f1", "反垃圾")
	cases := []struct {
		name string
		set  Set
		want string
	}{
		{"default name", Set{Group: 3, By: 10, Main: g},
			`{"base":7,"blueprints":{"main":{"name":"主蓝图","folder":null,"graph":` + string(JSON(g)) + `}},"deleted":[],"folders":{"f1":"反垃圾"}}`},
		{"named", Set{Group: 3, By: 10, Name: "反垃圾主图", Main: g},
			`{"base":7,"blueprints":{"main":{"name":"反垃圾主图","folder":null,"graph":` + string(JSON(g)) + `}},"deleted":[],"folders":{"f1":"反垃圾"}}`},
		{"no main keeps the head's", Set{Group: 3, By: 10},
			`{"base":7,"blueprints":{},"deleted":[],"folders":{"f1":"反垃圾"}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mustJSON(t, c.set.workspace(onHead)); got != c.want {
				t.Errorf("workspace\n got %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestReservedRefsAreBuiltButRejectedByTheCheck(t *testing.T) {
	g := Chain(Message, AddLabels("a").Ref("first"), AddLabels("b").Ref("join"), AddLabels("c").Ref("evt"), Record())
	r := validateMain(t, g)
	want := `[{"Field":"nodes/first/ref","Code":"ref_reserved"},{"Field":"nodes/join/ref","Code":"ref_reserved"},{"Field":"nodes/evt/ref","Code":"ref_reserved"}]`
	if got := mustJSON(t, r.Errors); got != want {
		t.Errorf("errors\n got %s\nwant %s", got, want)
	}
}

func TestNumberedRefsAreNeverReserved(t *testing.T) {
	up := Platform(7, 8)
	g := Chain(Message, Decision(up, YesNo("q", "q")), Condition("true"), KVRead("get", "k"), AddLabels("x"), Delete(), Record())
	r := validateMain(t, g)
	if got := mustJSON(t, r.Errors); got != `[]` {
		t.Errorf("errors = %s, want []", got)
	}
}

func TestIssuesListsEveryStructuralErrorByBlueprint(t *testing.T) {
	err := &blueprint.OpError{Reason: blueprint.ReasonGraphInvalid, Issues: &blueprint.Result{Blueprints: map[string]blueprint.BlueprintResult{
		"main": {Errors: []blueprint.FieldError{
			{Field: "nodes/a1/inputs/participant", Code: "ref_type", Param: "evt.message"},
			{Field: "edges/c1/yes", Code: "port_dup"},
		}},
		"k1": {Errors: []blueprint.FieldError{{Field: "nodes/x/config/text", Code: "too_long", Detail: "max 4096"}}},
		"k2": {Warnings: []blueprint.Warning{{Location: "nodes/y", Code: "unreachable"}}},
	}}}
	want := "\n\tk1: nodes/x/config/text too_long detail=max 4096" +
		"\n\tmain: nodes/a1/inputs/participant ref_type param=evt.message" +
		"\n\tmain: edges/c1/yes port_dup"
	if got := issues(err); got != want {
		t.Errorf("issues\n got %q\nwant %q", got, want)
	}
	wrapped := fmt.Errorf("commit: %w", err)
	if got := issues(wrapped); got != want {
		t.Errorf("issues of wrapped error\n got %q\nwant %q", got, want)
	}
	if got := issues(blueprint.ErrConflict); got != "" {
		t.Errorf("issues of conflict = %q, want empty", got)
	}
}

const msgEnrichOff = `{"images":false,"personal_channel":false,"public_pages":false,"references":false}`

func adSub() Blueprint {
	return Sub("ad", Message,
		PlainInput("target", TypeMessage).Required(),
		PlainInput("kw", TypeText).Default("价格").Help("关键词"),
	).Name("广告检测").Chain(
		Decision(Platform(7, 8), YesNo("spam", "是不是广告")).Input("material", "input.target"),
		Delete().Input("message", "input.target"),
		Ban(),
		Stop(),
	)
}

func TestSubBuildsAStartNodeAndALineFromIt(t *testing.T) {
	ad := adSub()
	if ad.Key != "ad" || ad.Name != "广告检测" || ad.Folder != "" || ad.Description != "" {
		t.Errorf("blueprint = %q %q %q %q, want ad 广告检测 and no folder or description", ad.Key, ad.Name, ad.Folder, ad.Description)
	}
	got := string(JSON(ad.Graph))
	want := compact(t, `{"schema":4,"nodes":[
		{"id":"start","kind":"start","ref":"","pos":[0,0],"config":{
			"enrich":`+msgEnrichOff+`,
			"event":"message",
			"inputs":[
				{"help":"","id":"i_target","name":"target","required":true,"type":"message"},
				{"default":"价格","help":"关键词","id":"i_kw","name":"kw","required":false,"type":"text"}
			]}},
		{"id":"d1","kind":"decision","name":"d1","ref":"d1","pos":[240,0],
		 "config":{"blocks":["message","sender"],"llm_upstream":{"id":7,"kind":"platform"},"model":{"preset_id":8},"questions":[{"instructions":"是不是广告","name":"spam","options":[],"type":"yes_no"}]},
		 "inputs":{"material":{"ref":"input.target"}}},
		{"id":"a1","kind":"delete_message","name":"a1","ref":"a1","pos":[480,0],"config":{},"inputs":{"message":{"ref":"input.target"}}},
		{"id":"a2","kind":"ban","name":"a2","ref":"a2","pos":[720,0],"config":{},"inputs":{"participant":{"ref":"evt.sender"}}},
		{"id":"s1","kind":"stop","name":"s1","ref":"s1","pos":[960,0],"config":{}}
	],"edges":[
		{"from":"start","port":"out","to":"d1"},
		{"from":"d1","port":"out","to":"a1"},
		{"from":"a1","port":"out","to":"a2"},
		{"from":"a2","port":"out","to":"s1"}
	]}`)
	if got != want {
		t.Errorf("graph\n got %s\nwant %s", got, want)
	}
}

func TestStartNodeConfigCarriesEventEnrichAndEveryKindOfPlainInput(t *testing.T) {
	cases := []struct {
		name string
		sub  Blueprint
		want string
	}{
		{"no inputs", Sub("k1", Message).Chain(), `{"enrich":` + msgEnrichOff + `,"event":"message","inputs":[]}`},
		{"member join with enrich", Sub("k1", MemberJoin).Enrich(nodes.EnrichReferences).Chain(),
			`{"enrich":{"personal_channel":false,"public_pages":false,"references":true},"event":"member_join","inputs":[]}`},
		{"join request", Sub("k1", JoinRequest).Chain(),
			`{"enrich":{"personal_channel":false,"public_pages":false,"references":false},"event":"join_request","inputs":[]}`},
		{"every type", Sub("k1", Message,
			PlainInput("who", TypeParticipant),
			PlainInput("n", TypeNumber).Default(5),
			PlainInput("on", TypeBool).Default(true).Required(),
			PlainInput("目标", TypeMessage).ID("i_target").Help("被检查的消息"),
		).Chain(),
			`{"enrich":` + msgEnrichOff + `,"event":"message","inputs":[` +
				`{"help":"","id":"i_who","name":"who","required":false,"type":"participant"},` +
				`{"default":5,"help":"","id":"i_n","name":"n","required":false,"type":"number"},` +
				`{"default":true,"help":"","id":"i_on","name":"on","required":true,"type":"bool"},` +
				`{"help":"被检查的消息","id":"i_target","name":"目标","required":false,"type":"message"}]}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n := c.sub.Graph.Nodes[0]
			if n.ID != "start" || n.Kind != "start" || n.Ref != "" || n.Name != "" {
				t.Errorf("start node = %s/%s/%q/%q, want start/start with no ref or name", n.ID, n.Kind, n.Ref, n.Name)
			}
			if got := string(n.Config); got != c.want {
				t.Errorf("config\n got %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestSubDefaultsItsNameToTheKeyAndTakesFolderAndDescription(t *testing.T) {
	b := Sub("k3f9a2", Message).Chain(Record())
	if b.Name != "k3f9a2" {
		t.Errorf("default name = %q, want k3f9a2", b.Name)
	}
	b = Sub("k3f9a2", Message).Name("广告").Folder("f1").Describe("拦广告").Chain(Record())
	if got := fmt.Sprintf("%s/%s/%s/%s", b.Key, b.Name, b.Folder, b.Description); got != "k3f9a2/广告/f1/拦广告" {
		t.Errorf("blueprint = %s, want k3f9a2/广告/f1/拦广告", got)
	}
}

func TestSubLinesNumberRefsOnTheirOwnAndAllowLooseNodes(t *testing.T) {
	b := Sub("k1", Message).Lines(FromStart(Decision(Platform(7, 8), YesNo("q", "q")), Record()), Loose(AddLabels("x")))
	var ids []string
	for _, n := range b.Graph.Nodes {
		ids = append(ids, n.ID)
	}
	if got, want := fmt.Sprint(ids), "[start d1 r1 l1]"; got != want {
		t.Errorf("ids = %s, want %s", got, want)
	}
	if got, want := mustJSON(t, b.Graph.Edges), `[{"from":"start","port":"out","to":"d1"},{"from":"d1","port":"out","to":"r1"}]`; got != want {
		t.Errorf("edges = %s, want %s", got, want)
	}
}

func TestCallNodeNamesTheSubAndFillsInputsByPlainInputID(t *testing.T) {
	g := Main(On(Message,
		Call("ad").Input("i_target", "evt.message").Const("i_kw", "价格").Failed(Record()),
		Call("ad").Input("i_target", "evt.reply_message").Const("i_kw", "代购").Const("i_n", 3).Const("i_on", false),
		AddLabels("ok"),
	))
	got := mustJSON(t, g.Nodes[3:])
	want := compact(t, `[
		{"id":"call1","kind":"call_blueprint","name":"call1","ref":"call1","pos":[240,0],"config":{"blueprint":"ad"},
		 "inputs":{"i_kw":{"const":"价格"},"i_target":{"ref":"evt.message"}}},
		{"id":"r1","kind":"record_sink","name":"r1","ref":"r1","pos":[480,160],"config":{"image_storage":"metadata"}},
		{"id":"call2","kind":"call_blueprint","name":"call2","ref":"call2","pos":[480,0],"config":{"blueprint":"ad"},
		 "inputs":{"i_kw":{"const":"代购"},"i_n":{"const":3},"i_on":{"const":false},"i_target":{"ref":"evt.reply_message"}}},
		{"id":"l1","kind":"add_labels","name":"l1","ref":"l1","pos":[720,0],"config":{"labels":["ok"]}}
	]`)
	if got != want {
		t.Errorf("nodes\n got %s\nwant %s", got, want)
	}
	if got, want := mustJSON(t, g.Edges), compact(t, `[
		{"from":"message","port":"out","to":"call1"},
		{"from":"call1","port":"failed","to":"r1"},
		{"from":"call1","port":"out","to":"call2"},
		{"from":"call2","port":"out","to":"l1"}
	]`); got != want {
		t.Errorf("edges\n got %s\nwant %s", got, want)
	}
}

func TestStopAndStartNodesAsPlainNodes(t *testing.T) {
	g := Chain(Message, StartNode(Message, PlainInput("x", TypeText)), Stop())
	got := mustJSON(t, g.Nodes[3:])
	want := compact(t, `[
		{"id":"start1","kind":"start","name":"start1","ref":"start1","pos":[240,0],"config":{"enrich":`+msgEnrichOff+`,"event":"message","inputs":[{"help":"","id":"i_x","name":"x","required":false,"type":"text"}]}},
		{"id":"s1","kind":"stop","name":"s1","ref":"s1","pos":[480,0],"config":{}}
	]`)
	if got != want {
		t.Errorf("nodes\n got %s\nwant %s", got, want)
	}
	sub := Sub("k1", Message).Chain(MessageSource(), Call("k2"))
	var ids []string
	for _, n := range sub.Graph.Nodes {
		ids = append(ids, n.ID+"/"+n.Kind)
	}
	if got, want := fmt.Sprint(ids), "[start/start src1/event_source call1/call_blueprint]"; got != want {
		t.Errorf("misplaced nodes in a sub = %s, want %s", got, want)
	}
}

func TestSubBuilderRejectsWhatItCannotExpress(t *testing.T) {
	cases := []struct {
		name  string
		build func()
		want  string
	}{
		{"node after stop", func() { Sub("k1", Message).Chain(Stop(), Record()) }, "bp: Stop must end its chain"},
		{"failed on a non-call node", func() { Chain(Message, Delete().Failed(Record())) }, "bp: Failed on a delete_message node"},
		{"event source line in a sub", func() { Sub("k1", Message).Lines(On(Message, Record())) }, "bp: a sub blueprint's lines start at its start node"},
		{"start line in the main blueprint", func() { Main(FromStart(Record())) }, "bp: FromStart outside a sub blueprint"},
		{"enrich on a non-source", func() { Kick().Enrich("images") }, "bp: Enrich on a kick node"},
		{"two lines from the start node", func() { Sub("k1", Message).Lines(FromStart(Record()), FromStart(Ban())) }, "bp: two lines from the start node"},
		{"default ID of a non-ASCII name", func() { Sub("k1", Message, PlainInput("目标", TypeMessage)).Chain() },
			"bp: plain input \"目标\" has no valid default ID i_目标; set one with .ID"},
		{"default ID over 32 characters", func() { Sub("k1", Message, PlainInput(strings.Repeat("n", 31), TypeText)).Chain() },
			"bp: plain input \"" + strings.Repeat("n", 31) + "\" has no valid default ID i_" + strings.Repeat("n", 31) + "; set one with .ID"},
		{"join naming no node in a sub", func() { Sub("k1", Message).Chain(Record(), Join("x9")) }, `bp: Join("x9") names no node`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := panicOf(c.build); got != c.want {
				t.Errorf("panic = %q, want %q", got, c.want)
			}
		})
	}
}

func TestWorkspaceCarriesSubBlueprintsAndDeletions(t *testing.T) {
	head := int64(41)
	ad := Sub("k3f9a2", Message).Name("广告检测").Folder("f1").Chain()
	plain := Sub("k2", MemberJoin).Describe("说明").Chain()
	w := Body(&head).WithFolder("f1", "反垃圾").WithSub(ad).WithSub(plain).WithDeleted("k77xq1", "k88")
	want := compact(t, `{"base":41,"blueprints":{
		"k2":{"name":"k2","folder":null,"graph":`+string(JSON(plain.Graph))+`,"description":"说明"},
		"k3f9a2":{"name":"广告检测","folder":"f1","graph":`+string(JSON(ad.Graph))+`}
	},"deleted":["k77xq1","k88"],"folders":{"f1":"反垃圾"}}`)
	if got := mustJSON(t, w); got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	if got, want := mustJSON(t, Body(&head)), `{"base":41,"blueprints":{},"deleted":[],"folders":{}}`; got != want {
		t.Errorf("WithSub / WithDeleted changed their receiver: %s, want %s", got, want)
	}
}

func TestSetPutsSubBlueprintsDeletionsAndFoldersOnTopOfTheHead(t *testing.T) {
	head := int64(7)
	ad := Sub("ad", Message).Folder("f2").Chain()
	onHead := Body(&head).WithFolder("f1", "反垃圾")
	s := Set{Group: 3, By: 10, Subs: []Blueprint{ad}, Deleted: []string{"old"}, Folders: map[string]string{"f2": "欢迎"}}
	want := compact(t, `{"base":7,"blueprints":{
		"ad":{"name":"ad","folder":"f2","graph":`+string(JSON(ad.Graph))+`}
	},"deleted":["old"],"folders":{"f1":"反垃圾","f2":"欢迎"}}`)
	if got := mustJSON(t, s.workspace(onHead)); got != want {
		t.Errorf("workspace\n got %s\nwant %s", got, want)
	}
	svc := s.workspace(onHead).service()
	if got, want := fmt.Sprintf("%q %v %v", svc.Blueprints["ad"].Folder, svc.Deleted, svc.Folders), `"f2" [old] map[f1:反垃圾 f2:欢迎]`; got != want {
		t.Errorf("service body = %s, want %s", got, want)
	}
}

func validateSet(t *testing.T, main blueprint.Graph, subs ...Blueprint) map[string][]string {
	t.Helper()
	set := blueprint.Set{Folders: map[string]string{}, Blueprints: map[string]blueprint.SetBlueprint{
		blueprint.MainKey: {Name: blueprint.DefaultMainName, Graph: main},
	}}
	for _, b := range subs {
		set.Blueprints[b.Key] = blueprint.SetBlueprint{Name: b.Name, Folder: b.Folder, Graph: b.Graph}
	}
	res := blueprint.ValidateSet(context.Background(), set, blueprint.ValidateOptions{})
	if res.Err != nil {
		t.Fatalf("ValidateSet: %v", res.Err)
	}
	out := map[string][]string{}
	for k, r := range res.Blueprints {
		out[k] = []string{}
		for _, e := range r.Errors {
			out[k] = append(out[k], e.Field+" "+e.Code+" "+e.Param)
		}
	}
	return out
}

// The example of the API guide: what bp builds for a sub blueprint and the calls into it is what
// the check parses.
func TestCheckAcceptsTheAdDetectionSubAndTwoCallsIntoIt(t *testing.T) {
	ad := Sub("ad", Message,
		PlainInput("目标", TypeMessage).ID("i_target").Required(),
		PlainInput("kw", TypeText).Default("价格"),
	).Name("广告检测").Chain(
		Decision(Platform(7, 8), YesNo("spam", "是不是广告")).Input("material", "input.目标"),
		Delete().Input("message", "input.目标"),
		Ban(),
		Stop(),
	)
	main := Chain(Message,
		Call("ad").Input("i_target", "evt.message").Failed(Record()),
		Call("ad").Input("i_target", "evt.reply_message").Const("i_kw", "代购"),
	)
	got := fmt.Sprint(validateSet(t, main, ad))
	if want := "map[ad:[] main:[]]"; got != want {
		t.Errorf("errors = %s, want %s", got, want)
	}
	got = fmt.Sprint(validateSet(t, Chain(Message, Call("ad").Const("i_kw", "代购")), ad))
	if want := "map[ad:[] main:[nodes/call1/inputs/i_target input_required 目标]]"; got != want {
		t.Errorf("call without its required input: errors = %s, want %s", got, want)
	}
}

func TestExplicitRefsInAFailedBranchAreNotNumberedAgain(t *testing.T) {
	g := Chain(Message, Call("ad").Failed(Record().Ref("r1")), Record())
	var ids []string
	for _, n := range g.Nodes[3:] {
		ids = append(ids, n.ID)
	}
	if got, want := fmt.Sprint(ids), "[call1 r1 r2]"; got != want {
		t.Errorf("ids = %s, want %s", got, want)
	}
}

func TestWithDeletedLeavesItsReceiversSliceAlone(t *testing.T) {
	w := Body(nil)
	w.Deleted = append(make([]string, 0, 4), "a")
	x := w.WithDeleted("b")
	_ = w.WithDeleted("c")
	if got, want := fmt.Sprint(x.Deleted, w.Deleted), "[a b] [a]"; got != want {
		t.Errorf("deleted = %s, want %s", got, want)
	}
}

func TestQuickTicksEveryBoxOfTheLinesEventAndGoesOnYesWithElseOnNo(t *testing.T) {
	g := Chain(Message, Quick().Else(Record()), Delete())
	got := mustJSON(t, g.Nodes[3:])
	want := compact(t, `[
		{"id":"q1","kind":"quick_condition","name":"q1","ref":"q1","pos":[240,0],
		 "config":{"not_admin":true,"not_auto_forward":true,"not_bot":true,"not_edited":true}},
		{"id":"r1","kind":"record_sink","name":"r1","ref":"r1","pos":[480,160],"config":{"image_storage":"metadata"}},
		{"id":"a1","kind":"delete_message","name":"a1","ref":"a1","pos":[480,0],"config":{},"inputs":{"message":{"ref":"evt.message"}}}
	]`)
	if got != want {
		t.Errorf("nodes\n got %s\nwant %s", got, want)
	}
	if got, want := mustJSON(t, g.Edges), compact(t, `[
		{"from":"message","port":"out","to":"q1"},
		{"from":"q1","port":"no","to":"r1"},
		{"from":"q1","port":"yes","to":"a1"}
	]`); got != want {
		t.Errorf("edges\n got %s\nwant %s", got, want)
	}
}

func TestQuickConfigTicksTheGivenBoxesAndLeavesTheEventsOthersUnticked(t *testing.T) {
	cases := []struct {
		name  string
		event string
		node  Node
		want  string
	}{
		{"one box on message", Message, Quick(nodes.QuickNotAdmin),
			`{"not_admin":true,"not_auto_forward":false,"not_bot":false,"not_edited":false}`},
		{"two boxes on message", Message, Quick(nodes.QuickNotBot, nodes.QuickNotEdited),
			`{"not_admin":false,"not_auto_forward":false,"not_bot":true,"not_edited":true}`},
		{"every box on member join", MemberJoin, Quick(), `{"not_added_by_admin":true,"not_bot":true}`},
		{"one box on member join", MemberJoin, Quick(nodes.QuickNotBot), `{"not_added_by_admin":false,"not_bot":true}`},
		{"join request has no boxes", JoinRequest, Quick(), `{}`},
		{"a box of another event is kept ticked", MemberJoin, Quick(nodes.QuickNotAdmin),
			`{"not_added_by_admin":false,"not_admin":true,"not_bot":false}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(Chain(c.event, c.node).Nodes[3].Config); got != c.want {
				t.Errorf("config = %s, want %s", got, c.want)
			}
		})
	}
}

func TestSwitchHangsBranchChainsOnBranchIDsAndGoesOnElse(t *testing.T) {
	g := Chain(Message,
		Switch(
			Branch("help", "/help", `evt.message.text == "/help"`, Delete()),
			Branch("rep", "", `evt.message.text startsWith "/report"`),
			Branch("b3", "其他命令", `evt.message.text startsWith "/"`, AddLabels("cmd"), Record()),
		),
		Quick(nodes.QuickNotAdmin),
		Record(),
	)
	got := mustJSON(t, g.Nodes[3:])
	want := compact(t, `[
		{"id":"sw1","kind":"switch","name":"sw1","ref":"sw1","pos":[240,0],"config":{"branches":[
			{"expr":"evt.message.text == \"/help\"","id":"help","name":"/help"},
			{"expr":"evt.message.text startsWith \"/report\"","id":"rep","name":""},
			{"expr":"evt.message.text startsWith \"/\"","id":"b3","name":"其他命令"}
		]}},
		{"id":"a1","kind":"delete_message","name":"a1","ref":"a1","pos":[480,160],"config":{},"inputs":{"message":{"ref":"evt.message"}}},
		{"id":"l1","kind":"add_labels","name":"l1","ref":"l1","pos":[480,320],"config":{"labels":["cmd"]}},
		{"id":"r1","kind":"record_sink","name":"r1","ref":"r1","pos":[720,320],"config":{"image_storage":"metadata"}},
		{"id":"q1","kind":"quick_condition","name":"q1","ref":"q1","pos":[480,0],
		 "config":{"not_admin":true,"not_auto_forward":false,"not_bot":false,"not_edited":false}},
		{"id":"r2","kind":"record_sink","name":"r2","ref":"r2","pos":[720,0],"config":{"image_storage":"metadata"}}
	]`)
	if got != want {
		t.Errorf("nodes\n got %s\nwant %s", got, want)
	}
	if got, want := mustJSON(t, g.Edges), compact(t, `[
		{"from":"message","port":"out","to":"sw1"},
		{"from":"sw1","port":"help","to":"a1"},
		{"from":"sw1","port":"b3","to":"l1"},
		{"from":"l1","port":"out","to":"r1"},
		{"from":"sw1","port":"else","to":"q1"},
		{"from":"q1","port":"yes","to":"r2"}
	]`); got != want {
		t.Errorf("edges\n got %s\nwant %s", got, want)
	}
}

func TestSwitchBranchesCanJoinTheLineAfterTheSwitch(t *testing.T) {
	g := Chain(Message, Switch(Branch("b1", "", `true`, Join("r1")), Branch("b2", "", `false`, Delete(), Join("r1"))), Record())
	if got, want := mustJSON(t, g.Edges), compact(t, `[
		{"from":"message","port":"out","to":"sw1"},
		{"from":"sw1","port":"b1","to":"r1"},
		{"from":"sw1","port":"b2","to":"a1"},
		{"from":"a1","port":"out","to":"r1"},
		{"from":"sw1","port":"else","to":"r1"}
	]`); got != want {
		t.Errorf("edges\n got %s\nwant %s", got, want)
	}
}

func TestQuickAndSwitchOnTheWrongEventAreRejectedByTheCheck(t *testing.T) {
	cases := []struct {
		name  string
		graph blueprint.Graph
		want  string
	}{
		{"a message box on a member join line", Chain(MemberJoin, Quick(nodes.QuickNotAdmin), Ban()),
			`[{"Field":"nodes/q1/config/not_admin","Code":"not_applicable"}]`},
		{"a message branch on a member join line", Chain(MemberJoin, Switch(Branch("b1", "", `evt.message.text == "x"`, Ban()))),
			// The same two problems as a condition node's expression on that line.
			`[{"Field":"nodes/sw1/config/branches/0/expr","Code":"ref_unknown","from":0,"to":11,"param":"evt.message"},` +
				`{"Field":"nodes/sw1/config/branches/0/expr","Code":"expr_unknown_field","from":4,"to":11,"param":"message"}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mustJSON(t, validateMain(t, c.graph).Errors); got != c.want {
				t.Errorf("errors\n got %s\nwant %s", got, c.want)
			}
		})
	}
}
