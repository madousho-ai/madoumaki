// Package bp builds blueprints for E2E tests and commits them. It is the only test code that changes
// with the graph format: scenarios describe the main blueprint as lines of nodes running from the
// event sources, and how that becomes graph JSON (IDs, refs, edges, ports, prefilled inputs, schema
// version) and how it reaches the group (a commit) lives only here.
package bp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

const (
	Message     = nodes.EventMessage
	MemberJoin  = nodes.EventMemberJoin
	JoinRequest = nodes.EventJoinRequest
)

// Node is one node of a line. Build it with the constructors and adjust it with the methods; every
// method returns a modified copy.
type Node struct {
	kind   string
	ref    string
	name   string
	event  string
	config map[string]any
	// inputs override the prefilled ones; a nil entry removes the prefill.
	inputs map[string]*nodes.Input
	no     []Node
	join   string
}

// Ref sets the node's ref, the name expressions use for it (d1 in d1.money.prob), which is also its
// ID. Without it refs are numbered per ref prefix in build order: d1, d2, c1, r1, a1, kvdb1...
// A ref condexpr.Reserved reports is built as given but rejected by the check as ref_reserved: the
// fixed roots evt, input and run, and every expr builtin such as first, join, len, all, sum or date.
func (n Node) Ref(ref string) Node { n.ref = ref; return n }

// Name sets the node's name; it defaults to the ref.
func (n Node) Name(name string) Node { n.name = name; return n }

// Set sets one config field.
func (n Node) Set(key string, v any) Node {
	c := maps.Clone(n.config)
	if c == nil {
		c = map[string]any{}
	}
	c[key] = v
	n.config = c
	return n
}

// Input fills data input port with a reference path such as "evt.reply_message", replacing what
// the editor would prefill. An empty path leaves the port unfilled.
func (n Node) Input(port, path string) Node {
	if path == "" {
		return n.setInput(port, nil)
	}
	return n.setInput(port, &nodes.Input{Ref: path})
}

// Const fills data input port with a constant.
func (n Node) Const(port string, v any) Node {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return n.setInput(port, &nodes.Input{Const: raw})
}

func (n Node) setInput(port string, in *nodes.Input) Node {
	m := maps.Clone(n.inputs)
	if m == nil {
		m = map[string]*nodes.Input{}
	}
	m[port] = in
	n.inputs = m
	return n
}

// Else runs chain when a condition is false; the line itself continues on true.
func (n Node) Else(chain ...Node) Node { n.no = chain; return n }

// Enrich turns on material enrichment fields (nodes.EnrichImages...) of an event source.
func (n Node) Enrich(fields ...string) Node {
	if n.kind != nodes.KindEventSource {
		panic("bp: Enrich on a " + n.kind + " node")
	}
	e := maps.Clone(n.config["enrich"].(map[string]any))
	for _, f := range fields {
		e[f] = true
	}
	return n.Set("enrich", e)
}

// Join ends a chain by connecting it to the node with ref, wherever that node is in the graph: two
// lines meeting at one execution input.
func Join(ref string) Node { return Node{join: ref} }

func node(kind string, config map[string]any) Node { return Node{kind: kind, config: config} }

// Source is the event source of event with nothing enriched; On adds one itself, use it with From
// to configure it.
func Source(event string) Node {
	raw, err := json.Marshal(nodes.DefaultSourceConfig(event))
	if err != nil {
		panic(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		panic(err)
	}
	n := node(nodes.KindEventSource, cfg)
	n.event = event
	return n
}

func MessageSource() Node     { return Source(Message) }
func MemberJoinSource() Node  { return Source(MemberJoin) }
func JoinRequestSource() Node { return Source(JoinRequest) }

// Upstream names the LLM upstream and model of a decision node.
type Upstream struct {
	// Group selects a group's own upstream instead of a platform one.
	Group    bool
	ID       int64
	PresetID int64
	// ModelID is used when PresetID is 0.
	ModelID string
}

func Platform(id, presetID int64) Upstream { return Upstream{ID: id, PresetID: presetID} }

type Question map[string]any

func YesNo(name, instructions string) Question {
	return Question{"name": name, "type": "yes_no", "instructions": instructions, "options": []any{}}
}

// Choice is a question answered with one of options, given as name, description pairs.
func Choice(name, instructions string, options ...[2]string) Question {
	opts := make([]any, len(options))
	for i, o := range options {
		opts[i] = map[string]any{"name": o[0], "description": o[1]}
	}
	return Question{"name": name, "type": "choice", "instructions": instructions, "options": opts}
}

// Decision asks the LLM upstream. Its blocks default to the default blocks of its line's event;
// override them with Set("blocks", ...).
func Decision(up Upstream, questions ...Question) Node {
	kind := nodes.UpstreamPlatform
	if up.Group {
		kind = nodes.UpstreamGroup
	}
	model := map[string]any{}
	if up.PresetID != 0 {
		model["preset_id"] = up.PresetID
	} else {
		model["model_id"] = up.ModelID
	}
	qs := make([]any, len(questions))
	for i, q := range questions {
		qs[i] = map[string]any(q)
	}
	return node(nodes.KindDecision, map[string]any{
		"llm_upstream": map[string]any{"kind": kind, "id": up.ID},
		"model":        model,
		"questions":    qs,
	})
}

func Condition(expr string) Node { return node(nodes.KindCondition, map[string]any{"expr": expr}) }

func AddLabels(labels ...string) Node {
	return node(nodes.KindAddLabels, map[string]any{"labels": append([]string{}, labels...)})
}

// Record writes an execution record; its subject is left empty (Input("subject", ...) sets one).
func Record() Node {
	return node(nodes.KindRecordSink, map[string]any{"image_storage": nodes.ImageStorageMetadata})
}

func Delete() Node { return node(nodes.KindDeleteMessage, map[string]any{}) }
func Kick() Node   { return node(nodes.KindKick, map[string]any{}) }
func Ban() Node    { return node(nodes.KindBan, map[string]any{}) }

func Mute(seconds int64) Node { return node(nodes.KindMute, map[string]any{"seconds": seconds}) }

// SendMessage sends text to the group; deleteAfter is in seconds, 0 keeps the message.
func SendMessage(text string, deleteAfter int64) Node {
	return node(nodes.KindSendMessage, map[string]any{"text": text, "mention_admins": false, "mentions": []any{}, "delete_after": deleteAfter})
}

// DMAdmins messages the group's admins (to is nodes.DMToOwner, DMToAdmins or DMToSelected).
func DMAdmins(to, text string, selected ...int64) Node {
	return node(nodes.KindDMAdmins, map[string]any{"to": to, "selected": append([]int64{}, selected...), "text": text})
}

// KVRead and KVWrite take only op and key; set the op's other fields (member, field, value, amount,
// seconds, if, expiry, expires_in) with Set, as fields an op does not use are rejected.
func KVRead(op, key string) Node {
	return node(nodes.KindKVRead, map[string]any{"op": op, "key": key, "max_wait": nodes.KVMaxWaitMin})
}

func KVWrite(op, key string) Node {
	return node(nodes.KindKVWrite, map[string]any{"op": op, "key": key, "max_wait": nodes.KVMaxWaitMin})
}

func Approve() Node { return node(nodes.KindApproveJoinRequest, map[string]any{}) }
func Decline() Node { return node(nodes.KindDeclineJoinRequest, map[string]any{}) }

const (
	evtMessage     = nodes.RootEvt + "." + nodes.VarMessage
	evtSender      = nodes.RootEvt + "." + nodes.VarSender
	evtMemberJoin  = nodes.RootEvt + "." + nodes.VarMemberJoin
	evtMember      = nodes.RootEvt + "." + nodes.VarMember
	evtJoinRequest = nodes.RootEvt + "." + nodes.VarJoinRequest
)

// prefill is what the editor fills into a newly placed node (contracts/graph.md §3.2); a row without
// an event applies on every event. Once the prefill table moves into nodes (T057), read it from there.
var prefill = map[string]map[string]map[string]string{
	nodes.KindDecision: {
		Message:     {nodes.PortMaterial: evtMessage},
		MemberJoin:  {nodes.PortMaterial: evtMemberJoin},
		JoinRequest: {nodes.PortMaterial: evtJoinRequest},
	},
	nodes.KindDeleteMessage:      {"": {nodes.PortMessage: evtMessage}},
	nodes.KindBan:                {Message: {nodes.PortParticipant: evtSender}, MemberJoin: {nodes.PortParticipant: evtMember}},
	nodes.KindKick:               {Message: {nodes.PortParticipant: evtSender}, MemberJoin: {nodes.PortParticipant: evtMember}},
	nodes.KindMute:               {Message: {nodes.PortParticipant: evtSender}, MemberJoin: {nodes.PortParticipant: evtMember}},
	nodes.KindApproveJoinRequest: {"": {nodes.PortJoinRequest: evtJoinRequest}},
	nodes.KindDeclineJoinRequest: {"": {nodes.PortJoinRequest: evtJoinRequest}},
}

func prefilled(kind, event string) map[string]nodes.Input {
	rows := prefill[kind]
	row, ok := rows[event]
	if !ok {
		row = rows[""]
	}
	if len(row) == 0 {
		return nil
	}
	out := make(map[string]nodes.Input, len(row))
	for port, path := range row {
		out[port] = nodes.Input{Ref: path}
	}
	return out
}

// Line is a chain of nodes run one after another, from an event source or from nowhere.
type Line struct {
	src   *Node
	chain []Node
}

// On is a line from the event source of event.
func On(event string, chain ...Node) Line {
	src := Source(event)
	return Line{src: &src, chain: chain}
}

// From is On with a configured event source, e.g. MessageSource().Enrich(nodes.EnrichImages).
func From(src Node, chain ...Node) Line { return Line{src: &src, chain: chain} }

// Loose is a line no event source reaches; its nodes never run.
func Loose(chain ...Node) Line { return Line{chain: chain} }

// Main builds a main blueprint: its three event sources, with lines run from some of them.
func Main(lines ...Line) blueprint.Graph {
	b := &builder{g: blueprint.NewMainGraph(), counts: map[string]int{}, refs: map[string]bool{}, wired: map[string]bool{}}
	for _, ev := range nodes.EventOrder {
		b.setSource(Source(ev))
	}
	for _, l := range lines {
		collectRefs(l.chain, b.refs)
	}
	for _, l := range lines {
		prev, event := "", ""
		if l.src != nil {
			event = l.src.event
			prev = blueprint.SourceNodeID(event)
			if b.wired[prev] {
				panic("bp: two lines from the " + event + " event source")
			}
			b.wired[prev] = true
			b.setSource(*l.src)
		}
		b.walk(prev, nodes.PortOut, l.chain, 1, b.nextRow(), event)
	}
	for _, ref := range b.joins {
		if !slices.ContainsFunc(b.g.Nodes, func(n blueprint.GraphNode) bool { return n.Ref == ref && ref != "" }) {
			panic(fmt.Sprintf("bp: Join(%q) names no node", ref))
		}
	}
	return b.g
}

// Chain builds a main blueprint with one line, from the event source of event.
func Chain(event string, chain ...Node) blueprint.Graph { return Main(On(event, chain...)) }

// ChainFrom is Chain with a configured event source.
func ChainFrom(src Node, chain ...Node) blueprint.Graph { return Main(From(src, chain...)) }

// JSON returns the graph as it is sent to the API.
func JSON(g blueprint.Graph) json.RawMessage {
	raw, err := json.Marshal(g)
	if err != nil {
		panic(err)
	}
	return raw
}

func collectRefs(chain []Node, refs map[string]bool) {
	for _, n := range chain {
		if n.ref != "" {
			refs[n.ref] = true
		}
		collectRefs(n.no, refs)
	}
}

type builder struct {
	g      blueprint.Graph
	counts map[string]int
	refs   map[string]bool
	wired  map[string]bool
	joins  []string
	rows   int
}

func (b *builder) nextRow() int {
	r := b.rows
	b.rows++
	return r
}

func (b *builder) setSource(src Node) {
	id := blueprint.SourceNodeID(src.event)
	for i := range b.g.Nodes {
		if b.g.Nodes[i].ID == id {
			b.g.Nodes[i].Config = marshal(src.config)
			return
		}
	}
	panic("bp: no event source for " + src.event)
}

func (b *builder) walk(prev, port string, chain []Node, col, row int, event string) {
	for i, n := range chain {
		if n.kind == "" {
			if i != len(chain)-1 {
				panic(fmt.Sprintf("bp: Join(%q) must end its chain", n.join))
			}
			b.edge(prev, port, n.join)
			b.joins = append(b.joins, n.join)
			return
		}
		if n.kind == nodes.KindEventSource {
			panic("bp: event source inside a chain")
		}
		id := b.add(n, event, col+i, row)
		b.edge(prev, port, id)
		prev, port = id, nodes.PortOut
		switch {
		case n.kind == nodes.KindCondition:
			port = nodes.PortYes
			if len(n.no) > 0 {
				b.walk(id, nodes.PortNo, n.no, col+i+1, b.nextRow(), event)
			}
		case len(n.no) > 0:
			panic("bp: Else on a " + n.kind + " node")
		}
	}
}

func (b *builder) add(n Node, event string, col, row int) string {
	ref := n.ref
	if ref == "" {
		k, ok := nodes.Get(n.kind)
		if !ok {
			panic("bp: no ref prefix for " + n.kind)
		}
		p := k.RefPrefix()
		for ref == "" || b.refs[ref] {
			b.counts[p]++
			ref = p + strconv.Itoa(b.counts[p])
		}
		b.refs[ref] = true
	}
	cfg := maps.Clone(n.config)
	if n.kind == nodes.KindDecision && event != "" {
		if _, ok := cfg["blocks"]; !ok {
			cfg["blocks"] = nodes.DefaultBlocks(event)
		}
	}
	inputs := prefilled(n.kind, event)
	for _, port := range slices.Sorted(maps.Keys(n.inputs)) {
		if in := n.inputs[port]; in != nil {
			if inputs == nil {
				inputs = map[string]nodes.Input{}
			}
			inputs[port] = *in
		} else {
			delete(inputs, port)
		}
	}
	if len(inputs) == 0 {
		inputs = nil
	}
	name := n.name
	if name == "" {
		name = ref
	}
	b.g.Nodes = append(b.g.Nodes, blueprint.GraphNode{ID: ref, Kind: n.kind, Name: name, Ref: ref,
		Pos: [2]float64{float64(240 * col), float64(160 * row)}, Config: marshal(cfg), Inputs: inputs})
	return ref
}

func (b *builder) edge(from, port, to string) {
	if from == "" {
		return
	}
	b.g.Edges = append(b.g.Edges, blueprint.Edge{From: from, Port: port, To: to})
}

func marshal(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

// Env is the running app commits go to; *testutil.AppEnv and fixtures embedding it implement it.
type Env interface {
	BlueprintService() *blueprint.Service
}

// Workspace is the request body of check, dry run and commit (data-model §4.2): the changed
// blueprints on top of Base. The methods return modified copies.
type Workspace struct {
	Base       *int64                        `json:"base"`
	Blueprints map[string]WorkspaceBlueprint `json:"blueprints"`
	Deleted    []string                      `json:"deleted"`
	Folders    map[string]string             `json:"folders"`
}

type WorkspaceBlueprint struct {
	Name string `json:"name"`
	// Folder is the folder key; nil when not in a folder.
	Folder *string         `json:"folder"`
	Graph  blueprint.Graph `json:"graph"`
	// Description only takes effect when the commit creates the blueprint.
	Description *string `json:"description,omitempty"`
}

// Body is a workspace on top of base (nil before the group's first commit) that changes nothing and
// has no folders.
func Body(base *int64) Workspace {
	return Workspace{Base: base, Blueprints: map[string]WorkspaceBlueprint{}, Deleted: []string{}, Folders: map[string]string{}}
}

// HeadBody is a workspace on top of the group's head commit that changes nothing; it carries the
// head's folders, since the body always holds the whole folder table.
func HeadBody(t testing.TB, env Env, groupID int64) Workspace {
	t.Helper()
	w, err := headBody(t.Context(), env, groupID)
	if err != nil {
		t.Fatalf("head of group %d: %v", groupID, err)
	}
	return w
}

func headBody(ctx context.Context, env Env, groupID int64) (Workspace, error) {
	list, err := env.BlueprintService().List(ctx, groupID)
	if err != nil {
		return Workspace{}, err
	}
	var head *int64
	if list.Head != nil {
		id := list.Head.ID
		head = &id
	}
	w := Body(head)
	for _, f := range list.Folders {
		w.Folders[f.Key] = f.Name
	}
	return w, nil
}

func (w Workspace) clone() Workspace {
	out := Workspace{Base: w.Base, Blueprints: maps.Clone(w.Blueprints), Deleted: slices.Clone(w.Deleted), Folders: maps.Clone(w.Folders)}
	if out.Blueprints == nil {
		out.Blueprints = map[string]WorkspaceBlueprint{}
	}
	if out.Deleted == nil {
		out.Deleted = []string{}
	}
	if out.Folders == nil {
		out.Folders = map[string]string{}
	}
	return out
}

// WithBlueprint changes the blueprint with key to b.
func (w Workspace) WithBlueprint(key string, b WorkspaceBlueprint) Workspace {
	out := w.clone()
	out.Blueprints[key] = b
	return out
}

// WithMain changes the main blueprint's graph to g, under the default name and in no folder.
func (w Workspace) WithMain(g blueprint.Graph) Workspace {
	return w.WithBlueprint(blueprint.MainKey, WorkspaceBlueprint{Name: blueprint.DefaultMainName, Graph: g})
}

// WithFolder adds a folder to the folder table.
func (w Workspace) WithFolder(key, name string) Workspace {
	out := w.clone()
	out.Folders[key] = name
	return out
}

// CommitBody is the request body of a commit.
type CommitBody struct {
	Workspace
	Message string `json:"message"`
}

func (w Workspace) WithMessage(message string) CommitBody {
	return CommitBody{Workspace: w.clone(), Message: message}
}

// DryRunBody is the request body of a dry run of the main blueprint.
type DryRunBody struct {
	Workspace
	Target string `json:"target"`
	// Sample is exactly one of record_id, trace_id and form.
	Sample any      `json:"sample"`
	Images [][]byte `json:"images,omitempty"`
}

func (w Workspace) DryRun(sample any) DryRunBody {
	return DryRunBody{Workspace: w.clone(), Target: blueprint.MainKey, Sample: sample}
}

// service is w as the blueprint service takes it, the way the HTTP layer converts it.
func (w Workspace) service() blueprint.WorkspaceBody {
	out := blueprint.WorkspaceBody{Base: w.Base, Deleted: w.Deleted, Folders: w.Folders,
		Blueprints: make(map[string]blueprint.WorkspaceBlueprint, len(w.Blueprints))}
	for k, b := range w.Blueprints {
		wb := blueprint.WorkspaceBlueprint{Name: b.Name, Graph: b.Graph, Description: b.Description}
		if b.Folder != nil {
			wb.Folder = *b.Folder
		}
		out.Blueprints[k] = wb
	}
	return out
}

// Set is what one commit writes to a group.
type Set struct {
	Group int64
	// By is the Telegram ID of the committer.
	By int64
	// Name is the main blueprint's name; empty means blueprint.DefaultMainName.
	Name string
	// Main replaces the main blueprint's graph; the zero Graph keeps the head's (and its name).
	Main    blueprint.Graph
	Message string
}

// workspace is s on top of head: blueprints and folders s does not mention stay as head has them.
func (s Set) workspace(head Workspace) Workspace {
	if s.Main.Schema == 0 && s.Main.Nodes == nil {
		return head.clone()
	}
	name := s.Name
	if name == "" {
		name = blueprint.DefaultMainName
	}
	return head.WithBlueprint(blueprint.MainKey, WorkspaceBlueprint{Name: name, Graph: s.Main})
}

// TryCommit commits s on top of the group's head commit through the blueprint service, the way
// every blueprint is written. For a commit that should be rejected or write nothing; Commit is for
// everything else.
func TryCommit(ctx context.Context, env Env, s Set) (*blueprint.CommitResult, error) {
	head, err := headBody(ctx, env, s.Group)
	if err != nil {
		return nil, err
	}
	return env.BlueprintService().Commit(ctx, s.Group, s.By, s.workspace(head).service(), s.Message)
}

// Committed is what Commit wrote: the new commit and the group's main blueprint row, which the
// temporary execution logs, debug mode and quota failure marks are addressed by.
type Committed struct {
	Commit int64
	Main   int64
}

// Commit commits s. It fails the test when the check rejects s, printing every structural error,
// and when s equals the head so that nothing was written.
func Commit(t testing.TB, env Env, s Set) Committed {
	t.Helper()
	res, err := TryCommit(t.Context(), env, s)
	if err != nil {
		t.Fatalf("bp.Commit: %v%s", err, issues(err))
	}
	if res.Commit == nil {
		t.Fatalf("bp.Commit to group %d wrote nothing: the head already is this workspace", s.Group)
	}
	return Committed{Commit: res.Commit.ID, Main: MainID(t, env, s.Group)}
}

// CommitMain is Commit of g as group groupID's main blueprint, by the Telegram user by.
func CommitMain(t testing.TB, env Env, groupID, by int64, g blueprint.Graph) Committed {
	t.Helper()
	return Commit(t, env, Set{Group: groupID, By: by, Main: g})
}

// MainID is the ID of the group's main blueprint row; the test fails when the group never
// committed, as the row only exists from the first commit on.
func MainID(t testing.TB, env Env, groupID int64) int64 {
	t.Helper()
	list, err := env.BlueprintService().List(t.Context(), groupID)
	if err != nil {
		t.Fatalf("blueprints of group %d: %v", groupID, err)
	}
	for _, b := range list.Blueprints {
		if b.IsMain {
			if b.ID == 0 {
				t.Fatalf("group %d's main blueprint has no row: the group never committed", groupID)
			}
			return b.ID
		}
	}
	t.Fatalf("group %d lists no main blueprint: %+v", groupID, list.Blueprints)
	return 0
}

func issues(err error) string {
	var oe *blueprint.OpError
	if !errors.As(err, &oe) || oe.Issues == nil {
		return ""
	}
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(oe.Issues.Blueprints)) {
		for _, fe := range oe.Issues.Blueprints[k].Errors {
			fmt.Fprintf(&b, "\n\t%s: %s %s", k, fe.Field, fe.Code)
			if fe.Param != "" {
				fmt.Fprintf(&b, " param=%s", fe.Param)
			}
			if fe.Detail != "" {
				fmt.Fprintf(&b, " detail=%s", fe.Detail)
			}
		}
	}
	return b.String()
}
