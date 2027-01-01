package blueprint

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/madousho-ai/madoumaki/internal/nodes"
)

// Path is one comparable item of a Set (contracts/commits.md §3.2). Exactly
// one of these shapes is used:
//
//	folder name:      Folder, Field "name"
//	blueprint field:  Blueprint, Field "name" or "folder"
//	node field:       Blueprint, Node, Field ("kind", "ref", "name", "description", "pos",
//	                  "config/<key>", "config/<list>/<item ID>", "inputs/<name>")
//	edge:             Blueprint, Node (from), Port; the value is the target node ID
type Path struct {
	Blueprint string
	Folder    string
	Node      string
	Port      string
	Field     string
}

const (
	FieldName        = "name"
	FieldFolder      = "folder"
	FieldKind        = "kind"
	FieldRef         = "ref"
	FieldDescription = "description"
	FieldPos         = "pos"
)

// ExistencePath is the path present exactly while the node, blueprint or
// folder p belongs to exists: a node's kind, a blueprint's or folder's name.
func (p Path) ExistencePath() Path {
	switch {
	case p.Folder != "":
		return Path{Folder: p.Folder, Field: FieldName}
	case p.Port != "":
		return Path{Blueprint: p.Blueprint, Node: p.Node, Field: FieldKind}
	case p.Node != "":
		return Path{Blueprint: p.Blueprint, Node: p.Node, Field: FieldKind}
	}
	return Path{Blueprint: p.Blueprint, Field: FieldName}
}

func (p Path) String() string {
	if p.Folder != "" {
		return "folders/" + p.Folder + "/" + p.Field
	}
	b := "blueprints/" + p.Blueprint
	switch {
	case p.Port != "":
		return b + "/edges/" + p.Node + "/" + p.Port
	case p.Node != "":
		return b + "/nodes/" + p.Node + "/" + p.Field
	}
	return b + "/" + p.Field
}

// PathValue is the canonical JSON of one path: equal values are equal bytes.
type PathValue struct {
	Value json.RawMessage
	// Position marks a node position, which a merge takes from "mine" and
	// never reports as a conflict.
	Position bool
	// Order marks the item order of a list kept by ID; the value is the ID array.
	Order bool
}

// idLists are the config lists merged item by item: kind → field → the item
// field holding the item's ID. Every other list is one path.
var idLists = map[string]map[string]string{
	nodes.KindSwitch:   {"branches": "id"},
	nodes.KindStart:    {"inputs": "id"},
	nodes.KindDecision: {"questions": "name"},
}

// IDLists is a copy of idLists for the generated static data, so the editor
// locates list items the way merges do without its own table.
func IDLists() map[string]map[string]string {
	out := make(map[string]map[string]string, len(idLists))
	for k, v := range idLists {
		out[k] = maps.Clone(v)
	}
	return out
}

// Paths flattens a set. Config the node cannot be read as a JSON object is
// kept whole under "config", so a broken config still compares.
func Paths(s Set) map[Path]PathValue {
	out := map[Path]PathValue{}
	for k, n := range s.Folders {
		out[Path{Folder: k, Field: FieldName}] = PathValue{Value: canon(n)}
	}
	for k, b := range s.Blueprints {
		out[Path{Blueprint: k, Field: FieldName}] = PathValue{Value: canon(b.Name)}
		if b.Folder != "" {
			out[Path{Blueprint: k, Field: FieldFolder}] = PathValue{Value: canon(b.Folder)}
		}
		graphPaths(out, k, b.Graph)
	}
	return out
}

func graphPaths(out map[Path]PathValue, key string, g Graph) {
	for _, n := range g.Nodes {
		at := func(field string) Path { return Path{Blueprint: key, Node: n.ID, Field: field} }
		out[at(FieldKind)] = PathValue{Value: canon(n.Kind)}
		if n.Ref != "" {
			out[at(FieldRef)] = PathValue{Value: canon(n.Ref)}
		}
		if n.Name != "" {
			out[at(FieldName)] = PathValue{Value: canon(n.Name)}
		}
		if n.Description != "" {
			out[at(FieldDescription)] = PathValue{Value: canon(n.Description)}
		}
		out[at(FieldPos)] = PathValue{Value: canon(n.Pos), Position: true}
		for name, in := range n.Inputs {
			out[at("inputs/"+name)] = PathValue{Value: canon(in)}
		}
		configPaths(out, at, n)
	}
	for _, e := range g.Edges {
		out[Path{Blueprint: key, Node: e.From, Port: e.Port}] = PathValue{Value: canon(e.To)}
	}
}

func configPaths(out map[Path]PathValue, at func(string) Path, n GraphNode) {
	if len(bytes.TrimSpace(n.Config)) == 0 {
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(n.Config, &fields); err != nil || fields == nil {
		out[at("config")] = PathValue{Value: canonRaw(n.Config)}
		return
	}
	for f, raw := range fields {
		idKey, listed := idLists[n.Kind][f]
		if !listed || !itemsByID(out, at, "config/"+f, idKey, raw) {
			out[at("config/"+f)] = PathValue{Value: canonRaw(raw)}
		}
	}
}

// itemsByID splits a list into one path per item plus its order. It reports
// false, leaving the list whole, when an item has no string ID or two share one.
func itemsByID(out map[Path]PathValue, at func(string) Path, field, idKey string, raw json.RawMessage) bool {
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	ids := make([]string, 0, len(items))
	values := make(map[string]json.RawMessage, len(items))
	for _, it := range items {
		var id string
		if json.Unmarshal(it[idKey], &id) != nil || id == "" || strings.Contains(id, "/") {
			return false
		}
		if _, dup := values[id]; dup {
			return false
		}
		b, err := json.Marshal(it)
		if err != nil {
			return false
		}
		ids = append(ids, id)
		values[id] = canonRaw(b)
	}
	for _, id := range ids {
		out[at(field+"/"+id)] = PathValue{Value: values[id]}
	}
	out[at(field)] = PathValue{Value: canon(ids), Order: true}
	return true
}

func canon(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return canonRaw(b)
}

// canonRaw re-encodes JSON with sorted keys and no spacing; numbers are kept
// as written so a large ID does not round through float64.
func canonRaw(raw []byte) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return append(json.RawMessage(nil), raw...)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return append(json.RawMessage(nil), raw...)
	}
	return b
}

// SortedPaths lists the paths of m in String order, so callers report in a
// stable order.
func SortedPaths(m map[Path]PathValue) []Path {
	ps := slices.Collect(maps.Keys(m))
	slices.SortFunc(ps, func(a, b Path) int { return strings.Compare(a.String(), b.String()) })
	return ps
}
