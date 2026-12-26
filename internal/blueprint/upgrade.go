package blueprint

import (
	"encoding/json"
	"strconv"

	"github.com/madousho-ai/madoumaki/internal/nodes"
)

var upgradeRefPrefix = map[string]string{
	nodes.KindDecision:   "d",
	nodes.KindRecordSink: "r",
	nodes.KindStop:       "s",
}

func needsUpgrade(g Graph) bool { return g.Schema >= 1 && g.Schema < GraphSchemaVersion }

func upgradeGraph(g Graph) Graph {
	if g.Schema == 1 {
		g = upgradeRefs(g)
		g.Schema = 2
	}
	if g.Schema == 2 {
		g = wireEvent(g, nodes.KindRecordSink)
		g.Schema = 3
	}
	return g
}

// Schema 1 had no refs and decisions read the event implicitly.
func upgradeRefs(g Graph) Graph {
	counts := map[string]int{}
	seen := false
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Kind == nodes.KindEventSource && !seen {
			n.Ref = "src"
			seen = true
			continue
		}
		p, ok := upgradeRefPrefix[n.Kind]
		if !ok {
			p = n.Kind
		}
		counts[p]++
		n.Ref = p + strconv.Itoa(counts[p])
	}
	return wireEvent(g, nodes.KindDecision)
}

// wireEvent connects the source's own event to every node of kind that does not read one yet, so the
// upgraded graph behaves as the node did when it read the event implicitly.
func wireEvent(g Graph, kind string) Graph {
	var src *GraphNode
	for i := range g.Nodes {
		if g.Nodes[i].Kind == nodes.KindEventSource {
			src = &g.Nodes[i]
			break
		}
	}
	if src == nil {
		return g
	}
	var cfg struct {
		Event string `json:"event"`
	}
	_ = json.Unmarshal(src.Config, &cfg)
	port := nodes.VarMessage
	switch cfg.Event {
	case nodes.EventMemberJoin:
		port = nodes.VarMemberJoin
	case nodes.EventJoinRequest:
		port = nodes.VarJoinRequest
	}
	used := map[string]bool{}
	wired := map[string]bool{}
	for _, e := range g.Edges {
		used[e.ID] = true
		if e.To.Port == nodes.PortEvent {
			wired[e.To.Node] = true
		}
	}
	next := 1
	for _, n := range g.Nodes {
		if n.Kind != kind || wired[n.ID] {
			continue
		}
		id := "u" + strconv.Itoa(next)
		for used[id] {
			next++
			id = "u" + strconv.Itoa(next)
		}
		used[id] = true
		next++
		g.Edges = append(g.Edges, Edge{ID: id, From: PortRef{Node: src.ID, Port: port}, To: PortRef{Node: n.ID, Port: nodes.PortEvent}})
	}
	return g
}
