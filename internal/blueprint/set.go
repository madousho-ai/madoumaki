package blueprint

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/store"
)

const MainKey = store.MainBlueprintKey

const DefaultMainName = "主蓝图"

type Set struct {
	Base       *int64
	Folders    map[string]string
	Blueprints map[string]SetBlueprint
}

type SetBlueprint struct {
	Name   string
	Folder string
	Graph  Graph
	// VersionID is set only for a blueprint taken unchanged from the base commit.
	VersionID *int64
}

type WorkspaceBody struct {
	Base       *int64                        `json:"base"`
	Blueprints map[string]WorkspaceBlueprint `json:"blueprints"`
	Deleted    []string                      `json:"deleted"`
	Folders    map[string]string             `json:"folders"`
}

type WorkspaceBlueprint struct {
	Name   string `json:"name"`
	Folder string `json:"folder"`
	Graph  Graph  `json:"graph"`
	// Description only takes effect when the commit creates the blueprint's row.
	Description *string `json:"description,omitempty"`
	// Bundle, like Description, only takes effect when the commit creates the blueprint's row.
	Bundle *BundleRef `json:"bundle,omitempty"`
}

// BundleRef is where an imported blueprint came from: the bundle's ID and its key in that bundle.
type BundleRef struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

func EmptySet() Set {
	return Set{
		Folders:    map[string]string{},
		Blueprints: map[string]SetBlueprint{MainKey: {Name: DefaultMainName, Graph: NewMainGraph()}},
	}
}

func (s Set) Keys() []string {
	out := make([]string, 0, len(s.Blueprints))
	for k := range s.Blueprints {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Signature of a sub blueprint, computed from its start node on every call and
// never stored; a graph without a readable start node has the zero signature.
func Signature(g Graph) nodes.Signature {
	sig, _ := signatureOf(g)
	return sig
}

func signatureOf(g Graph) (nodes.Signature, bool) {
	if g.Schema != GraphSchemaVersion {
		return nodes.Signature{}, false
	}
	var start *GraphNode
	for i := range g.Nodes {
		if g.Nodes[i].Kind != nodes.KindStart {
			continue
		}
		if start != nil {
			return nodes.Signature{}, false
		}
		start = &g.Nodes[i]
	}
	if start == nil {
		return nodes.Signature{}, false
	}
	k, _ := nodes.Get(nodes.KindStart)
	cfg, errs := k.ParseConfig(start.Config)
	sc, ok := cfg.(*nodes.StartConfig)
	if len(errs) > 0 || !ok {
		return nodes.Signature{}, false
	}
	return sc.Signature(), true
}

type commitFolder struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

func encodeFolders(f map[string]string) (string, error) {
	out := make([]commitFolder, 0, len(f))
	for k, n := range f {
		out = append(out, commitFolder{Key: k, Name: n})
	}
	slices.SortFunc(out, func(a, b commitFolder) int {
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
	b, err := json.Marshal(out)
	return string(b), err
}

type loadedCommit struct {
	commit *store.BlueprintCommit
	set    Set
	ids    map[string]int64
}

// loadCommit reads a commit as a Set. A commit of another group reads as not
// found, the same as one GC removed.
func loadCommit(ctx context.Context, db *gorm.DB, groupID, commitID int64) (*loadedCommit, error) {
	c, items, err := store.GetCommit(ctx, db, groupID, commitID)
	if err != nil {
		return nil, err
	}
	var fs []commitFolder
	if err := json.Unmarshal([]byte(c.Folders), &fs); err != nil {
		return nil, err
	}
	id := c.ID
	out := &loadedCommit{commit: c, set: Set{Base: &id, Folders: map[string]string{}, Blueprints: map[string]SetBlueprint{}}, ids: map[string]int64{}}
	for _, f := range fs {
		out.set.Folders[f.Key] = f.Name
	}
	for _, it := range items {
		b, err := store.GetBlueprint(ctx, db, groupID, it.BlueprintID)
		if err != nil {
			return nil, err
		}
		v, err := store.GetVersionByID(ctx, db, groupID, it.VersionID)
		if err != nil {
			return nil, err
		}
		g, err := DecodeGraph([]byte(v.Graph), b.IsMain != nil && *b.IsMain)
		if err != nil {
			return nil, err
		}
		vid := v.ID
		sb := SetBlueprint{Name: it.Name, Graph: g, VersionID: &vid}
		if it.FolderKey != nil {
			sb.Folder = *it.FolderKey
		}
		out.set.Blueprints[b.Key] = sb
		out.ids[b.Key] = b.ID
	}
	return out, nil
}

func (s *Service) Resolve(ctx context.Context, groupID int64, base *int64, req WorkspaceBody) (Set, error) {
	out, _, err := s.resolve(ctx, s.o.DB, groupID, base, req)
	return out, err
}

func (s *Service) resolve(ctx context.Context, db *gorm.DB, groupID int64, base *int64, req WorkspaceBody) (Set, *loadedCommit, error) {
	out := EmptySet()
	var lc *loadedCommit
	if base != nil {
		var err error
		lc, err = loadCommit(ctx, db, groupID, *base)
		if errors.Is(err, store.ErrNotFound) {
			return Set{}, nil, ErrBaseGone
		}
		if err != nil {
			return Set{}, nil, err
		}
		out = Set{Base: lc.set.Base, Blueprints: map[string]SetBlueprint{}}
		for k, b := range lc.set.Blueprints {
			out.Blueprints[k] = b
		}
	}
	for _, k := range req.Deleted {
		if k != MainKey {
			delete(out.Blueprints, k)
		}
	}
	for k, b := range req.Blueprints {
		g := copyGraph(b.Graph)
		if k == MainKey {
			FillSources(&g)
		}
		out.Blueprints[k] = SetBlueprint{Name: b.Name, Folder: b.Folder, Graph: g}
	}
	out.Folders = make(map[string]string, len(req.Folders))
	for k, n := range req.Folders {
		out.Folders[k] = n
	}
	// Deleting a folder takes its blueprints out of it. Only blueprints taken from the base are
	// moved here: the editor did not send them, so it cannot have done it. A sent blueprint still
	// naming a missing folder is the editor's mistake and the check reports folder_missing.
	for k, b := range out.Blueprints {
		if _, sent := req.Blueprints[k]; sent || b.Folder == "" {
			continue
		}
		if _, ok := out.Folders[b.Folder]; !ok {
			b.Folder = ""
			out.Blueprints[k] = b
		}
	}
	return out, lc, nil
}

func copyGraph(g Graph) Graph {
	out := Graph{Schema: g.Schema, Nodes: append([]GraphNode{}, g.Nodes...), Edges: append([]Edge{}, g.Edges...)}
	return out
}
