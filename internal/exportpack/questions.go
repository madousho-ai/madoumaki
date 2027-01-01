package exportpack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
)

const graphCacheSize = 64

// graphSource reads the graphs a record ran with. A frame's graph is looked up through the record's
// commit (commit item -> version id); the version number in the frame is the fallback once GC has
// removed the commit but kept the version.
type graphSource struct {
	commit    func(ctx context.Context, groupID, id int64) ([]store.BlueprintCommitItem, error)
	version   func(ctx context.Context, groupID, id int64) (*store.BlueprintVersion, error)
	versionOf func(ctx context.Context, groupID, blueprintID int64, version int) (*store.BlueprintVersion, error)
}

type graphCache struct {
	src     graphSource
	order   []string
	graphs  map[string]*blueprint.Graph
	commits map[int64]map[int64]int64
}

func newGraphCache(src graphSource) *graphCache {
	return &graphCache{src: src, graphs: map[string]*blueprint.Graph{}, commits: map[int64]map[int64]int64{}}
}

func (c *graphCache) commitItems(ctx context.Context, groupID, commitID int64) (map[int64]int64, error) {
	if m, ok := c.commits[commitID]; ok {
		return m, nil
	}
	items, err := c.src.commit(ctx, groupID, commitID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	m := map[int64]int64{}
	for _, it := range items {
		m[it.BlueprintID] = it.VersionID
	}
	if len(c.commits) >= graphCacheSize {
		clear(c.commits)
	}
	c.commits[commitID] = m
	return m, nil
}

// graph returns nil, not an error, when neither the commit nor the version is left: the record is
// still exported, only without questions and without values that need the graph to be classified.
func (c *graphCache) graph(ctx context.Context, groupID, commitID int64, bp records.FrameBlueprint, main bool) (*blueprint.Graph, error) {
	items, err := c.commitItems(ctx, groupID, commitID)
	if err != nil {
		return nil, err
	}
	versionID, inCommit := items[bp.ID]
	key := fmt.Sprintf("%d/%d", bp.ID, bp.Version)
	if inCommit {
		key = "v" + strconv.FormatInt(versionID, 10)
	}
	if g, ok := c.graphs[key]; ok {
		i := slices.Index(c.order, key)
		c.order = append(slices.Delete(c.order, i, i+1), key)
		return g, nil
	}
	var v *store.BlueprintVersion
	if inCommit {
		v, err = c.src.version(ctx, groupID, versionID)
	} else {
		v, err = c.src.versionOf(ctx, groupID, bp.ID, bp.Version)
	}
	var g *blueprint.Graph
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return nil, err
	case v.BlueprintID != 0 && v.BlueprintID != bp.ID:
	default:
		if decoded, err := blueprint.DecodeGraph([]byte(v.Graph), main); err == nil {
			g = &decoded
		}
	}
	if len(c.order) >= graphCacheSize {
		delete(c.graphs, c.order[0])
		c.order = c.order[1:]
	}
	c.graphs[key] = g
	c.order = append(c.order, key)
	return g, nil
}

type outQuestion struct {
	ID           string      `json:"id"`
	Type         string      `json:"type"`
	Instructions string      `json:"instructions"`
	Yes          string      `json:"yes"`
	No           string      `json:"no"`
	Options      []outOption `json:"options"`
}

type outOption struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (r *row) questions(nodeID string) []outQuestion {
	if r.graph == nil {
		return nil
	}
	for _, n := range r.graph.Nodes {
		if n.ID != nodeID {
			continue
		}
		if n.Kind != nodes.KindDecision {
			return nil
		}
		var cfg struct {
			Questions []nodes.Question `json:"questions"`
		}
		if json.Unmarshal(n.Config, &cfg) != nil || cfg.Questions == nil {
			return nil
		}
		out := make([]outQuestion, len(cfg.Questions))
		for i, q := range cfg.Questions {
			o := outQuestion{ID: q.Name, Type: q.Type, Instructions: r.text(q.Instructions), Yes: r.text(q.Yes), No: r.text(q.No), Options: []outOption{}}
			for _, op := range q.Options {
				o.Options = append(o.Options, outOption{Name: op.Name, Description: r.text(op.Description)})
			}
			out[i] = o
		}
		return out
	}
	return nil
}
