package blueprint

import (
	"context"

	"github.com/madousho-ai/madoumaki/internal/llmupstreams"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

const (
	FileFormat  = "madoumaki.blueprints"
	FileVersion = 1
)

type File struct {
	Format     string
	Version    int
	Folder     *FileFolder
	Blueprints []FileItem
}

type FileFolder struct {
	Name string
}

type FileItem struct {
	Name        string
	Description string
	Graph       Graph
}

type exporter struct {
	s         *Service
	groupID   int64
	protocols map[llmupstreams.LLMUpstreamRef]string
}

func (s *Service) newExporter(groupID int64) *exporter {
	return &exporter{s: s, groupID: groupID, protocols: map[llmupstreams.LLMUpstreamRef]string{}}
}

func (e *exporter) protocol(ctx context.Context, ref llmupstreams.LLMUpstreamRef) (string, error) {
	if p, ok := e.protocols[ref]; ok {
		return p, nil
	}
	p := ""
	if chk := e.s.checker(); chk != nil {
		c, err := chk.Check(ctx, e.groupID, ref, llmupstreams.ModelChoice{})
		if err != nil {
			return "", err
		}
		if c.Found {
			p = c.Protocol
		}
	}
	e.protocols[ref] = p
	return p, nil
}

func (e *exporter) item(ctx context.Context, name, description string, g Graph) (FileItem, error) {
	var err error
	out := g
	out.Nodes = make([]GraphNode, len(g.Nodes))
	for i, n := range g.Nodes {
		protocol := ""
		if n.Kind == nodes.KindDecision {
			if ref, ok := nodes.DecisionUpstream(n.Config); ok {
				if protocol, err = e.protocol(ctx, ref); err != nil {
					return FileItem{}, err
				}
			}
		}
		cfg, err := nodes.ExportConfig(n.Kind, n.Config)
		if err != nil {
			return FileItem{}, err
		}
		if protocol != "" {
			if cfg, err = nodes.WithDecisionProtocol(cfg, protocol); err != nil {
				return FileItem{}, err
			}
		}
		n.Config = cfg
		out.Nodes[i] = n
	}
	return FileItem{Name: name, Description: description, Graph: out}, nil
}
