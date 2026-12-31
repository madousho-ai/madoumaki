package blueprint

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/llmupstreams"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

// GroupLLMUpstreamUsers lists the decision nodes of the head commit that use
// the group LLM upstream.
func (s *Service) GroupLLMUpstreamUsers(ctx context.Context, db *gorm.DB, groupID, groupLLMUpstreamID int64) ([]llmupstreams.NodeRef, error) {
	lc, err := s.head(ctx, db, groupID)
	if err != nil || lc == nil {
		return nil, err
	}
	var out []llmupstreams.NodeRef
	for _, k := range lc.set.Keys() {
		b := lc.set.Blueprints[k]
		for _, n := range b.Graph.Nodes {
			if n.Kind != nodes.KindDecision {
				continue
			}
			var c struct {
				LLMUpstream struct {
					Kind string `json:"kind"`
					ID   int64  `json:"id"`
				} `json:"llm_upstream"`
			}
			if json.Unmarshal(n.Config, &c) != nil {
				continue
			}
			if c.LLMUpstream.Kind == nodes.UpstreamGroup && c.LLMUpstream.ID == groupLLMUpstreamID {
				out = append(out, llmupstreams.NodeRef{BlueprintID: lc.ids[k], BlueprintName: b.Name, NodeID: n.ID, NodeName: n.Name})
			}
		}
	}
	return out, nil
}
