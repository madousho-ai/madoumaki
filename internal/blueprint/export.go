package blueprint

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/llmupstreams"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/store"
)

const (
	BundleFormat  = "madoumaki.blueprints"
	BundleVersion = 2

	BundleSubs     = "subs"
	BundleFragment = "fragment"
	BundleGroup    = "group"

	MaxBundleRef = 64

	ReasonFragmentEvents      = "fragment_events"
	ReasonFragmentOutsideVars = "fragment_outside_vars"
	ReasonKVPrefixInvalid     = "kv_prefix_invalid"

	CodeOutsideVar = "outside_var"
)

// Bundle is the file a user downloads (research R24). It holds only what a commit holds, minus what
// nodes.ExportConfig strips: no bypasses, main blueprint switch, debug mode, history, group KV content
// or secrets.
type Bundle struct {
	Format   string `json:"format"`
	Version  int    `json:"version"`
	ID       string `json:"id" doc:"New on every export; an import records it with each blueprint it creates"`
	Kind     string `json:"kind" enum:"subs,fragment,group"`
	KVPrefix string `json:"kv_prefix,omitempty" doc:"Already added to every KV node's key; informational"`
	// Main is the whole main blueprint, only in a group bundle.
	Main *BundleMain `json:"main,omitempty" required:"false" doc:"Only in a group bundle: the whole main blueprint"`
	// Fragment is the selected main blueprint nodes, only in a fragment bundle.
	Fragment   *BundleFragmentPart `json:"fragment,omitempty" required:"false" doc:"Only in a fragment bundle"`
	Blueprints []BundleBlueprint   `json:"blueprints" doc:"Sub blueprints: the selected ones, the ones the fragment calls, or all of them"`
	Folders    []BundleFolder      `json:"folders,omitempty" required:"false" doc:"Only in a group bundle"`
}

type BundleMain struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Graph       Graph  `json:"graph"`
}

type BundleFragmentPart struct {
	Event *string `json:"event" nullable:"true" doc:"The event every selected node runs under; null when none is reached from an event source"`
	Graph Graph   `json:"graph" doc:"The selected nodes and the edges between them"`
}

type BundleBlueprint struct {
	Key         string  `json:"key" doc:"Key in the exporting group; an import records it as bundle_key"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Folder      *string `json:"folder,omitempty" required:"false" doc:"Folder key; only in a group bundle"`
	Graph       Graph   `json:"graph"`
}

type BundleFolder struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type ExportRequest struct {
	Commit     int64
	Kind       string
	Blueprints []string
	Nodes      []string
	KVPrefix   string
}

type exporter struct {
	s         *Service
	groupID   int64
	protocols map[llmupstreams.LLMUpstreamRef]string
	prefix    string
	kvErrs    []FieldError
}

func (s *Service) newExporter(groupID int64, prefix string) *exporter {
	return &exporter{s: s, groupID: groupID, protocols: map[llmupstreams.LLMUpstreamRef]string{}, prefix: prefix}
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

// graph prepares one graph for the file: KV keys prefixed and checked, configs stripped by
// nodes.ExportConfig, decision nodes told their LLM upstream's protocol. Bad prefixed keys are
// collected under key in e.kvErrs rather than returned, so every one is listed.
func (e *exporter) graph(ctx context.Context, key string, g Graph) (Graph, error) {
	var err error
	out := g
	out.Nodes = make([]GraphNode, len(g.Nodes))
	out.Edges = append([]Edge{}, g.Edges...)
	for i, n := range g.Nodes {
		if e.prefix != "" && (n.Kind == nodes.KindKVRead || n.Kind == nodes.KindKVWrite) {
			if n.Config, err = e.prefixKey(key, n); err != nil {
				return Graph{}, err
			}
		}
		protocol := ""
		if n.Kind == nodes.KindDecision {
			if ref, ok := nodes.DecisionUpstream(n.Config); ok {
				if protocol, err = e.protocol(ctx, ref); err != nil {
					return Graph{}, err
				}
			}
		}
		cfg, err := nodes.ExportConfig(n.Kind, n.Config)
		if err != nil {
			return Graph{}, err
		}
		if protocol != "" {
			if cfg, err = nodes.WithDecisionProtocol(cfg, protocol); err != nil {
				return Graph{}, err
			}
		}
		n.Config = cfg
		out.Nodes[i] = n
	}
	return out, nil
}

// kvKey reads the key of a KV node's config. The configs come from a commit that passed the check, so
// one without a readable string key is exported as is rather than failing the whole export.
func kvKey(cfg json.RawMessage) (map[string]json.RawMessage, string, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(cfg, &fields) != nil {
		return nil, "", false
	}
	var k string
	if raw, ok := fields["key"]; !ok || json.Unmarshal(raw, &k) != nil {
		return nil, "", false
	}
	return fields, k, true
}

// prefixKey adds the prefix to a KV node's key and runs the node's own config check on the result, so a
// prefixed key is held to exactly the rules a typed one is.
func (e *exporter) prefixKey(key string, n GraphNode) (json.RawMessage, error) {
	fields, k, ok := kvKey(n.Config)
	if !ok {
		return n.Config, nil
	}
	b, err := json.Marshal(e.prefix + k)
	if err != nil {
		return nil, err
	}
	fields["key"] = b
	cfg, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	kind, _ := nodes.Get(n.Kind)
	_, fes := kind.ParseConfig(cfg)
	for _, fe := range fes {
		if fe.Path == "key" || strings.HasPrefix(fe.Path, "key/") {
			e.kvErrs = append(e.kvErrs, FieldError{Field: "blueprints/" + key + "/nodes/" + n.ID + "/config/" + fe.Path, Code: fe.Code, Param: fe.Param})
		}
	}
	return cfg, nil
}

func bundleID() string { return rand.Text() }

// Export writes a bundle of one commit of the group. A commit of another group or one GC removed is
// store.ErrNotFound; what the editor has not committed is never in it.
func (s *Service) Export(ctx context.Context, groupID int64, req ExportRequest) (*Bundle, error) {
	if strings.Contains(req.KVPrefix, "{{") {
		return nil, invalid("kv_prefix", nodes.CodeInvalidChars)
	}
	lc, err := loadCommit(ctx, s.o.DB, groupID, req.Commit)
	if err != nil {
		return nil, err
	}
	out := &Bundle{Format: BundleFormat, Version: BundleVersion, ID: bundleID(), Kind: req.Kind, KVPrefix: req.KVPrefix, Blueprints: []BundleBlueprint{}}
	e := s.newExporter(groupID, req.KVPrefix)
	var subs []string
	switch req.Kind {
	case BundleSubs:
		if subs, err = pickSubs(lc.set, req.Blueprints); err != nil {
			return nil, err
		}
	case BundleFragment:
		frag, called, err := s.fragment(ctx, e, lc.set, req.Nodes)
		if err != nil {
			return nil, err
		}
		out.Fragment, subs = frag, called
	case BundleGroup:
		main := lc.set.Blueprints[MainKey]
		g, err := e.graph(ctx, MainKey, main.Graph)
		if err != nil {
			return nil, err
		}
		desc, err := s.description(ctx, groupID, lc, MainKey)
		if err != nil {
			return nil, err
		}
		out.Main = &BundleMain{Name: main.Name, Description: desc, Graph: g}
		for _, k := range lc.set.Keys() {
			if k != MainKey {
				subs = append(subs, k)
			}
		}
		out.Folders = []BundleFolder{}
		for _, k := range slices.Sorted(maps.Keys(lc.set.Folders)) {
			out.Folders = append(out.Folders, BundleFolder{Key: k, Name: lc.set.Folders[k]})
		}
	default:
		return nil, invalid("kind", nodes.CodeUnknownValue)
	}
	for _, k := range subs {
		b := lc.set.Blueprints[k]
		g, err := e.graph(ctx, k, b.Graph)
		if err != nil {
			return nil, err
		}
		desc, err := s.description(ctx, groupID, lc, k)
		if err != nil {
			return nil, err
		}
		bb := BundleBlueprint{Key: k, Name: b.Name, Description: desc, Graph: g}
		if req.Kind == BundleGroup && b.Folder != "" {
			f := b.Folder
			bb.Folder = &f
		}
		out.Blueprints = append(out.Blueprints, bb)
	}
	if len(e.kvErrs) > 0 {
		return nil, &OpError{Reason: ReasonKVPrefixInvalid, Fields: e.kvErrs}
	}
	return out, nil
}

func (s *Service) description(ctx context.Context, groupID int64, lc *loadedCommit, key string) (string, error) {
	id, ok := lc.ids[key]
	if !ok {
		return "", nil
	}
	b, err := store.GetBlueprint(ctx, s.o.DB, groupID, id)
	if err != nil {
		return "", err
	}
	return b.Description, nil
}

func pickSubs(set Set, keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, invalid("blueprints", nodes.CodeRequired)
	}
	var out []string
	for i, k := range keys {
		_, ok := set.Blueprints[k]
		if !ok || k == MainKey {
			return nil, invalid("blueprints/"+strconv.Itoa(i), nodes.CodeUnknownValue)
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out, nil
}

// fragment cuts the selected nodes out of the main blueprint with the edges between them, and returns
// the sub blueprints its call nodes name. Event sources cannot be selected: the fragment is wired to an
// event's line by whoever imports it.
func (s *Service) fragment(ctx context.Context, e *exporter, set Set, ids []string) (*BundleFragmentPart, []string, error) {
	if len(ids) == 0 {
		return nil, nil, invalid("nodes", nodes.CodeRequired)
	}
	main := set.Blueprints[MainKey].Graph
	byID := map[string]GraphNode{}
	for _, n := range main.Nodes {
		byID[n.ID] = n
	}
	picked := map[string]bool{}
	for i, id := range ids {
		n, ok := byID[id]
		switch {
		case !ok:
			return nil, nil, invalid("nodes/"+strconv.Itoa(i), nodes.CodeUnknownValue)
		case n.Kind == nodes.KindEventSource:
			return nil, nil, invalid("nodes/"+strconv.Itoa(i), nodes.CodeNotApplicable)
		}
		picked[id] = true
	}
	g := Graph{Schema: main.Schema, Nodes: []GraphNode{}, Edges: []Edge{}}
	for _, n := range main.Nodes {
		if picked[n.ID] {
			g.Nodes = append(g.Nodes, n)
		}
	}
	for _, ed := range main.Edges {
		if picked[ed.From] && picked[ed.To] {
			g.Edges = append(g.Edges, ed)
		}
	}
	res := ValidateSet(ctx, Set{Folders: set.Folders, Blueprints: map[string]SetBlueprint{MainKey: set.Blueprints[MainKey]}}, ValidateOptions{})
	events := res.Blueprints[MainKey].NodeEvents
	var event *string
	var mixed []FieldError
	for _, n := range g.Nodes {
		ev, ok := events[n.ID]
		if !ok {
			continue
		}
		if event == nil {
			event = &ev
		} else if *event != ev {
			mixed = append(mixed, FieldError{Field: "nodes/" + n.ID, Code: CodeEventMixed, Param: ev})
		}
	}
	if len(mixed) > 0 {
		return nil, nil, &OpError{Reason: ReasonFragmentEvents, Fields: mixed}
	}
	if fes := outsideVars(main, g, picked); len(fes) > 0 {
		return nil, nil, &OpError{Reason: ReasonFragmentOutsideVars, Fields: fes}
	}
	var called []string
	for _, n := range g.Nodes {
		if n.Kind != nodes.KindCallBlueprint {
			continue
		}
		var cfg struct {
			Blueprint string `json:"blueprint"`
		}
		if json.Unmarshal(n.Config, &cfg) != nil || cfg.Blueprint == MainKey {
			continue
		}
		if _, ok := set.Blueprints[cfg.Blueprint]; ok && !slices.Contains(called, cfg.Blueprint) {
			called = append(called, cfg.Blueprint)
		}
	}
	slices.Sort(called)
	out, err := e.graph(ctx, MainKey, g)
	if err != nil {
		return nil, nil, err
	}
	return &BundleFragmentPart{Event: event, Graph: out}, called, nil
}

// outsideVars lists each expression or template field of a selected node that reads the blueprint
// variable of a node left out: after import that name would read nothing, or another node's value.
func outsideVars(main, frag Graph, picked map[string]bool) []FieldError {
	owner := map[string]string{}
	for _, n := range main.Nodes {
		if n.Ref != "" {
			owner[n.Ref] = n.ID
		}
	}
	var out []FieldError
	for _, n := range frag.Nodes {
		kind, ok := nodes.Get(n.Kind)
		if !ok {
			continue
		}
		cfg, _ := kind.ParseConfig(n.Config)
		rc, ok := cfg.(nodes.RefConfig)
		if !ok {
			continue
		}
		for _, rt := range rc.RefTexts() {
			var refs []condexpr.Ref
			if rt.Template {
				refs, _ = condexpr.TemplateRefs(rt.Text)
			} else {
				refs, _ = condexpr.Refs(rt.Text)
			}
			seen := map[string]bool{}
			for _, r := range refs {
				id, ok := owner[r.Root]
				if !ok || picked[id] || seen[r.Root] {
					continue
				}
				seen[r.Root] = true
				out = append(out, FieldError{Field: "nodes/" + n.ID + "/config/" + rt.Field, Code: CodeOutsideVar, Param: r.Root})
			}
		}
	}
	return out
}
