// Package bp builds blueprint graphs for E2E tests. Scenarios describe a blueprint as a chain of
// nodes; how that becomes graph JSON (ports, data wires, refs, schema version) lives only here, so a
// change to the graph format changes this package and not the scenarios.
package bp

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

const (
	Message     = nodes.TypeMessage
	MemberJoin  = nodes.TypeMemberJoin
	JoinRequest = nodes.TypeJoinRequest
)

// Node is one node of a chain. Build it with the constructors and adjust it with the methods; every
// method returns a modified copy.
type Node struct {
	kind   string
	ref    string
	name   string
	config map[string]any
	// wires maps a data input port to the event source variable feeding it; "" leaves it unwired.
	wires map[string]string
	no    []Node
}

// Ref sets the node's ref, the name expressions use for it (d1 in d1.money.prob). Without it refs
// are numbered per kind in chain order: d1, d2, c1, r1, a1, kvdb1...
func (n Node) Ref(ref string) Node { n.ref = ref; return n }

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

// Wire feeds data input port from the event source variable srcVar, e.g. Wire("event",
// "reply_message") makes a record node record the replied-to message. An empty srcVar leaves the port
// unconnected.
func (n Node) Wire(port, srcVar string) Node {
	w := maps.Clone(n.wires)
	if w == nil {
		w = map[string]string{}
	}
	w[port] = srcVar
	n.wires = w
	return n
}

// Else runs nodes when a condition is false; the chain itself continues on true.
func (n Node) Else(chain ...Node) Node { n.no = chain; return n }

func node(kind string, config map[string]any) Node { return Node{kind: kind, config: config} }

// Source is the event source with the editor's default config; Chain adds one itself, use it with
// ChainFrom to configure it.
func Source(event string) Node {
	raw, err := json.Marshal(nodes.DefaultSourceConfig(event))
	if err != nil {
		panic(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		panic(err)
	}
	return node(nodes.KindEventSource, cfg)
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

// Decision asks the LLM upstream. Its blocks default to the event's default blocks; override them
// with Set("blocks", ...).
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

// Record writes an execution record of the event (Wire("event", ...) picks another subject).
func Record() Node {
	return node(nodes.KindRecordSink, map[string]any{"image_storage": nodes.ImageStorageMetadata})
}

func Stop() Node   { return node(nodes.KindStop, map[string]any{}) }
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

// Chain builds a graph: an event source for event, then nodes run one after another.
func Chain(event string, chain ...Node) blueprint.Graph { return ChainFrom(Source(event), chain...) }

// ChainFrom is Chain with a configured source node, e.g. Source(Message).Set("edits", true).
func ChainFrom(src Node, chain ...Node) blueprint.Graph {
	event, _ := src.config["event"].(string)
	b := &builder{event: event, counts: map[string]int{}, refs: map[string]bool{}}
	srcID := b.add(src, 0, 0)
	b.src = srcID
	b.chain(srcID, nodes.PortOut, chain, 1, 0)
	b.wire()
	return blueprint.Graph{Schema: blueprint.GraphSchemaVersion, Nodes: b.nodes, Edges: b.edges}
}

// JSON returns the graph as it is sent to the API.
func JSON(g blueprint.Graph) json.RawMessage {
	raw, err := json.Marshal(g)
	if err != nil {
		panic(err)
	}
	return raw
}

type builder struct {
	event   string
	src     string
	nodes   []blueprint.GraphNode
	edges   []blueprint.Edge
	counts  map[string]int
	refs    map[string]bool
	pending []pendingNode
}

type pendingNode struct {
	ref, kind string
	raw       json.RawMessage
	wires     map[string]string
}

var refPrefix = map[string]string{
	nodes.KindEventSource: "src",
	nodes.KindDecision:    "d",
	nodes.KindCondition:   "c",
	nodes.KindAddLabels:   "l",
	nodes.KindRecordSink:  "r",
	nodes.KindStop:        "s",
	nodes.KindKVRead:      "kvdb",
	nodes.KindKVWrite:     "kvdb",
}

func (b *builder) add(n Node, x, y int) string {
	ref := n.ref
	if ref == "" {
		p := refPrefix[n.kind]
		if p == "" {
			p = "a"
		}
		if n.kind == nodes.KindEventSource {
			ref = p
		} else {
			for ref == "" || b.refs[ref] {
				b.counts[p]++
				ref = p + strconv.Itoa(b.counts[p])
			}
		}
	}
	b.refs[ref] = true
	cfg := maps.Clone(n.config)
	if n.kind == nodes.KindDecision {
		if _, ok := cfg["blocks"]; !ok {
			cfg["blocks"] = nodes.DefaultBlocks(b.event)
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		panic(err)
	}
	name := n.name
	if name == "" {
		name = ref
	}
	b.nodes = append(b.nodes, blueprint.GraphNode{ID: ref, Kind: n.kind, Ref: ref, Name: name,
		Position: blueprint.Position{X: float64(240 * x), Y: float64(160 * y)}, Config: raw})
	b.pending = append(b.pending, pendingNode{ref: ref, kind: n.kind, raw: raw, wires: n.wires})
	return ref
}

func (b *builder) edge(from, fromPort, to, toPort string) {
	b.edges = append(b.edges, blueprint.Edge{ID: "e" + strconv.Itoa(len(b.edges)+1),
		From: blueprint.PortRef{Node: from, Port: fromPort}, To: blueprint.PortRef{Node: to, Port: toPort}})
}

func (b *builder) chain(prev, port string, chain []Node, x, y int) {
	for i, n := range chain {
		id := b.add(n, x+i, y)
		b.edge(prev, port, id, nodes.PortIn)
		prev, port = id, nodes.PortOut
		if n.kind == nodes.KindCondition {
			port = nodes.PortYes
			if len(n.no) > 0 {
				b.chain(id, nodes.PortNo, n.no, x+i+1, y+1)
			}
		}
	}
}

// wire connects data inputs the way the editor would: a ref in an expression or template to the
// node it names, and every other required input to the first event variable of its type. A node
// whose config does not parse only gets its explicit wires, so invalid graphs stay buildable.
func (b *builder) wire() {
	var src *nodes.Source
	kinds := map[string]nodes.Kind{}
	for _, p := range b.pending {
		k, ok := nodes.Get(p.kind)
		if !ok {
			continue
		}
		kinds[p.ref] = k
		if p.kind == nodes.KindEventSource {
			if c, errs := k.ParseConfig(p.raw, nil); len(errs) == 0 {
				if sc, ok := c.(*nodes.EventSourceConfig); ok {
					src = &nodes.Source{Ref: p.ref, Config: sc}
				}
			}
		}
	}
	for _, p := range b.pending {
		if p.kind == nodes.KindEventSource {
			continue
		}
		done := map[string]bool{}
		for _, port := range slices.Sorted(maps.Keys(p.wires)) {
			done[port] = true
			if v := p.wires[port]; v != "" && b.src != "" {
				b.edge(b.src, v, p.ref, port)
			}
		}
		k := kinds[p.ref]
		if k == nil || src == nil {
			continue
		}
		cfg, errs := k.ParseConfig(p.raw, src)
		if len(errs) > 0 {
			continue
		}
		if rc, ok := cfg.(nodes.RefConfig); ok {
			for _, in := range rc.RefInputs() {
				owner := kinds[in.Root]
				if done[in.Port] || owner == nil {
					continue
				}
				done[in.Port] = true
				b.edge(in.Root, owner.RefVar(in.Field), p.ref, in.Port)
			}
		}
		for _, port := range k.Ports(cfg) {
			if port.Kind != nodes.PortDataIn || !port.Required || done[port.Name] {
				continue
			}
			for _, v := range nodes.Events[src.Config.Event].Vars {
				if !v.Nullable && nodes.TypeAccepts(port.Type, v.Type) {
					b.edge(b.src, v.Name, p.ref, port.Name)
					break
				}
			}
		}
	}
}
