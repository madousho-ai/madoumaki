package blueprint

import "github.com/madousho-ai/madoumaki/internal/nodes"

// stripProtocols drops the decision protocol hint from a graph about to be
// stored. It is only for comparing on import; left in the database it turns
// wrong as soon as the node is pointed at an LLM upstream of another protocol.
func stripProtocols(g Graph) (Graph, error) {
	out := g
	out.Nodes = append([]GraphNode(nil), g.Nodes...)
	for i, n := range out.Nodes {
		if n.Kind != nodes.KindDecision {
			continue
		}
		cfg, had, err := nodes.StripDecisionProtocol(n.Config)
		if err != nil {
			return Graph{}, err
		}
		if had {
			out.Nodes[i].Config = cfg
		}
	}
	return out, nil
}
