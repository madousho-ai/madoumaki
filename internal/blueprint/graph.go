package blueprint

import (
	"encoding/json"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

const GraphSchemaVersion = 4

type Graph struct {
	Schema int         `json:"schema"`
	Nodes  []GraphNode `json:"nodes"`
	Edges  []Edge      `json:"edges"`
}

type GraphNode struct {
	ID          string                 `json:"id"`
	Kind        string                 `json:"kind"`
	Name        string                 `json:"name,omitempty"`
	Description string                 `json:"description,omitempty"`
	Ref         string                 `json:"ref"`
	Pos         [2]float64             `json:"pos"`
	Config      json.RawMessage        `json:"config,omitempty"`
	Inputs      map[string]nodes.Input `json:"inputs,omitempty"`
}

// Edge is an execution edge; (From, Port) is its identity, since one
// execution output carries at most one edge.
type Edge struct {
	From string `json:"from"`
	Port string `json:"port"`
	To   string `json:"to"`
}

// SourceNodeID is the fixed ID of the main blueprint's event source for an
// event: the ID is the event, so nothing else stores which event a source is.
func SourceNodeID(event string) string { return event }

// DecodeGraph parses a stored or submitted graph. Only the main blueprint gets
// missing event sources filled in; a sub blueprint has none.
func DecodeGraph(raw []byte, main bool) (Graph, error) {
	var g Graph
	if err := json.Unmarshal(raw, &g); err != nil {
		return Graph{}, err
	}
	if g.Nodes == nil {
		g.Nodes = []GraphNode{}
	}
	if g.Edges == nil {
		g.Edges = []Edge{}
	}
	if main {
		FillSources(&g)
	}
	return g, nil
}

// FillSources appends an event source for every event in nodes.EventOrder
// whose fixed ID is absent, so adding an event kind later needs no migration.
// An existing node holding that ID is kept even if its kind is wrong; the
// check reports it rather than this silently replacing user data.
func FillSources(g *Graph) {
	have := make(map[string]bool, len(g.Nodes))
	for _, n := range g.Nodes {
		have[n.ID] = true
	}
	for i, ev := range nodes.EventOrder {
		id := SourceNodeID(ev)
		if have[id] {
			continue
		}
		cfg, _ := json.Marshal(nodes.DefaultSourceConfig(ev))
		g.Nodes = append(g.Nodes, GraphNode{
			ID: id, Kind: nodes.KindEventSource, Pos: [2]float64{0, float64(160 * i)}, Config: cfg,
		})
	}
}

// NewMainGraph is the graph of a main blueprint that was never committed.
func NewMainGraph() Graph {
	g := Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{}, Edges: []Edge{}}
	FillSources(&g)
	return g
}

// nodeSchemaName derives the OpenAPI component name from the kind
// ("dm_admins" → "DmAdminsNode"); generated clients depend on these names.
func nodeSchemaName(kind string) string {
	var b strings.Builder
	for part := range strings.SplitSeq(kind, "_") {
		if part == "" {
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String() + "Node"
}

const schemaRefPrefix = "#/components/schemas/"

func closed(props map[string]*huma.Schema) *huma.Schema {
	return &huma.Schema{Type: huma.TypeObject, Properties: props, AdditionalProperties: false}
}

func boolS() *huma.Schema { return &huma.Schema{Type: huma.TypeBoolean} }
func strS() *huma.Schema  { return &huma.Schema{Type: huma.TypeString} }
func intS() *huma.Schema  { return &huma.Schema{Type: huma.TypeInteger, Format: "int64"} }
func numS() *huma.Schema  { return &huma.Schema{Type: huma.TypeNumber} }

func enumS(v ...string) *huma.Schema {
	e := make([]any, len(v))
	for i, s := range v {
		e[i] = s
	}
	return &huma.Schema{Type: huma.TypeString, Enum: e}
}

// 新节点种类必须在这里登记：漏了会落到最后那个不收任何字段的空对象上，它的配置字段全部被拒。
func configSchema(kind string) *huma.Schema {
	switch kind {
	case nodes.KindEventSource:
		return closed(map[string]*huma.Schema{
			"enrich": closed(map[string]*huma.Schema{
				nodes.EnrichReferences: boolS(), nodes.EnrichPublicPages: boolS(),
				nodes.EnrichImages: boolS(), nodes.EnrichPersonalChannel: boolS(),
			}),
		})
	case nodes.KindStart:
		s := closed(map[string]*huma.Schema{
			"event": enumS(nodes.EventOrder...),
			"inputs": {Type: huma.TypeArray, MaxItems: new(nodes.MaxPlainInputs), Items: closed(map[string]*huma.Schema{
				"id": strS(), "name": strS(), "type": enumS(nodes.PlainTypes...), "required": boolS(), "default": {}, "help": strS(),
			})},
			"enrich": closed(map[string]*huma.Schema{
				nodes.EnrichReferences: boolS(), nodes.EnrichPublicPages: boolS(),
				nodes.EnrichImages: boolS(), nodes.EnrichPersonalChannel: boolS(),
			}),
		})
		s.Required = []string{"event"}
		return s
	case nodes.KindCallBlueprint:
		s := closed(map[string]*huma.Schema{"blueprint": strS()})
		s.Required = []string{"blueprint"}
		return s
	case nodes.KindDecision:
		return closed(map[string]*huma.Schema{
			"protocol": strS(),
			"llm_upstream": closed(map[string]*huma.Schema{
				"kind": enumS(nodes.UpstreamPlatform, nodes.UpstreamGroup),
				"id":   intS(),
			}),
			"model": closed(map[string]*huma.Schema{
				"preset_id": intS(), "model_id": strS(), "extra_params": strS(),
			}),
			"blocks": {Type: huma.TypeArray, Items: strS()},
			"questions": {Type: huma.TypeArray, Items: closed(map[string]*huma.Schema{
				"name":         strS(),
				"type":         enumS("yes_no", "choice"),
				"instructions": strS(),
				"yes":          strS(),
				"no":           strS(),
				"options": {Type: huma.TypeArray, Items: closed(map[string]*huma.Schema{
					"name": strS(), "description": strS(),
				})},
			})},
		})
	case nodes.KindCondition:
		s := closed(map[string]*huma.Schema{"expr": strS()})
		s.Required = []string{"expr"}
		return s
	case nodes.KindQuickCondition:
		// Every key of every event is accepted here: which boxes an event has is
		// decided by Bind (not_applicable), which knows the event; the schema does not.
		props := map[string]*huma.Schema{}
		for _, ev := range nodes.EventOrder {
			for _, it := range nodes.QuickItems(ev) {
				props[it.Key] = boolS()
			}
		}
		return closed(props)
	case nodes.KindSwitch:
		s := closed(map[string]*huma.Schema{
			"branches": {Type: huma.TypeArray, Items: closed(map[string]*huma.Schema{
				"id": strS(), "name": strS(), "expr": strS(),
			})},
		})
		s.Required = []string{"branches"}
		return s
	case nodes.KindMute:
		s := closed(map[string]*huma.Schema{"seconds": {Type: huma.TypeInteger, Format: "int64", Minimum: new(float64(0)), Maximum: new(float64(nodes.MaxMuteSeconds))}})
		s.Required = []string{"seconds"}
		return s
	case nodes.KindSendMessage:
		s := closed(map[string]*huma.Schema{
			"text":           strS(),
			"mention_admins": boolS(),
			"mentions": {Type: huma.TypeArray, MaxItems: new(nodes.MaxMentions), Items: closed(map[string]*huma.Schema{
				"id": intS(), "username": strS(),
			})},
			"delete_after": {Type: huma.TypeInteger, Format: "int64", Minimum: new(float64(0)), Maximum: new(float64(nodes.MaxDeleteAfter))},
		})
		s.Required = []string{"text", "mention_admins", "mentions", "delete_after"}
		return s
	case nodes.KindDMAdmins:
		s := closed(map[string]*huma.Schema{
			"to":       enumS(nodes.DMToOwner, nodes.DMToAdmins, nodes.DMToSelected),
			"selected": {Type: huma.TypeArray, MaxItems: new(nodes.MaxDMRecipients), Items: intS()},
			"text":     strS(),
		})
		s.Required = []string{"to", "selected", "text"}
		return s
	case nodes.KindRecordSink:
		s := closed(map[string]*huma.Schema{"image_storage": enumS(nodes.ImageStorageMetadata, nodes.ImageStorageStored)})
		s.Required = []string{"image_storage"}
		return s
	case nodes.KindAddLabels:
		s := closed(map[string]*huma.Schema{
			"labels": {Type: huma.TypeArray, Items: strS()},
		})
		s.Required = []string{"labels"}
		return s
	case nodes.KindKVRead, nodes.KindKVWrite:
		ops := groupkv.ReadOps
		if kind == nodes.KindKVWrite {
			ops = groupkv.WriteOps
		}
		props := map[string]*huma.Schema{
			"op":       enumS(ops...),
			"key":      strS(),
			"member":   strS(),
			"field":    strS(),
			"max_wait": {Type: huma.TypeInteger, Format: "int64", Minimum: new(float64(nodes.KVMaxWaitMin)), Maximum: new(float64(nodes.KVMaxWaitMax))},
		}
		if kind == nodes.KindKVWrite {
			props["value"], props["amount"], props["seconds"] = strS(), strS(), strS()
			props["if"] = enumS(nodes.KVIfAlways, nodes.KVIfAbsent, nodes.KVIfPresent)
			props["expiry"] = enumS(nodes.KVExpiryClear, nodes.KVExpiryKeep, nodes.KVExpirySeconds)
			props["expires_in"] = strS()
		}
		s := closed(props)
		s.Required = []string{"op", "key", "max_wait"}
		return s
	}
	return closed(map[string]*huma.Schema{})
}

func inputsSchema() *huma.Schema {
	return &huma.Schema{Type: huma.TypeObject, AdditionalProperties: closed(map[string]*huma.Schema{
		"ref":   strS(),
		"const": {},
	})}
}

func nodeSchema(kind string) *huma.Schema {
	s := closed(map[string]*huma.Schema{
		"id":          strS(),
		"kind":        enumS(kind),
		"name":        strS(),
		"description": strS(),
		"ref":         strS(),
		"pos":         {Type: huma.TypeArray, Items: numS(), MinItems: new(2), MaxItems: new(2)},
		"config":      configSchema(kind),
		"inputs":      inputsSchema(),
	})
	s.Required = []string{"kind"}
	return s
}

func (GraphNode) Schema(r huma.Registry) *huma.Schema {
	out := &huma.Schema{
		Discriminator: &huma.Discriminator{PropertyName: "kind", Mapping: map[string]string{}},
	}
	for _, k := range nodes.All() {
		name := nodeSchemaName(k.Name())
		if _, ok := r.Map()[name]; !ok {
			s := nodeSchema(k.Name())
			s.PrecomputeMessages()
			r.Map()[name] = s
		}
		ref := schemaRefPrefix + name
		out.OneOf = append(out.OneOf, &huma.Schema{Ref: ref})
		out.Discriminator.Mapping[k.Name()] = ref
	}
	return out
}
