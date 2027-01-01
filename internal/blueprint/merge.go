package blueprint

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

// Conflict kinds.
const (
	// Both sides changed the path to different values.
	ConflictValue = "value"
	// Both sides reordered the items of a list kept by ID.
	ConflictOrder = "order"
	// One side deleted the node or blueprint, the other changed it.
	ConflictDeleted = "deleted"
	// One side deleted a node the other side connected a new edge to.
	ConflictEdgeTarget = "edge_target"
	// One side deleted a sub blueprint the other side added or changed a call to.
	ConflictCallee = "callee"
)

// Conflict is one item a merge could not decide (contracts/commits.md §3.4). For a deleted node or
// blueprint there is one per path the other side changed in it. Base, Theirs and Mine are canonical
// JSON, nil where that side has no value (absent or deleted).
type Conflict struct {
	Kind   string
	Path   Path
	Base   json.RawMessage
	Theirs json.RawMessage
	Mine   json.RawMessage
}

// Renamed kinds: what Merge changed in "mine" before merging (contracts/commits.md §3.1).
const (
	RenamedID   = "id"
	RenamedRef  = "ref"
	RenamedName = "name"
)

// Renamed is one change to "mine": a node ID or ref (Node is the node's ID after the change) or a sub
// blueprint name.
type Renamed struct {
	Blueprint string
	Kind      string
	Node      string
	From      string
	To        string
}

// Merge is the three-way merge of base b, theirs h (the head) and mine m (contracts/commits.md §3). It
// touches no database. The result is based on h; with conflicts it holds my value at each conflict, and for
// a delete-versus-change the side that kept the item. A blueprint whose merged content equals h's (or m's)
// keeps that side's SetBlueprint, so an unchanged one keeps its VersionID.
func Merge(b, h, m Set) (Set, []Conflict, []Renamed) {
	m, renamed := tidyMine(b, h, m)
	pb, ph, pm := Paths(b), Paths(h), Paths(m)
	mg := &merger{b: b, h: h, m: m, pb: pb, ph: ph, pm: pm, out: map[Path]PathValue{}, settled: map[string]bool{}}
	mg.paths()
	mg.blueprints()
	mg.nodes()
	mg.orders()
	mg.prune()
	mg.edgeTargets()
	mg.callees()
	mg.prune()
	set := mg.build()
	slices.SortStableFunc(mg.conflicts, func(x, y Conflict) int { return strings.Compare(x.Path.String(), y.Path.String()) })
	return set, mg.conflicts, renamed
}

type merger struct {
	b, h, m    Set
	pb, ph, pm map[Path]PathValue
	out        map[Path]PathValue
	conflicts  []Conflict
	// settled are the blueprints blueprints() decided as a whole; nodes() leaves them alone.
	settled map[string]bool
}

func (g *merger) union() []Path {
	all := maps.Clone(g.pb)
	maps.Copy(all, g.ph)
	maps.Copy(all, g.pm)
	return SortedPaths(all)
}

func get(m map[Path]PathValue, p Path) (json.RawMessage, bool) {
	v, ok := m[p]
	return v.Value, ok
}

// sameValue compares canonical JSON by meaning: paths.go keeps numbers as written, so 1 and 1.0 are
// different bytes; a merge must not call that a change.
func sameValue(a, b json.RawMessage, aok, bok bool) bool {
	if aok != bok {
		return false
	}
	if !aok || bytes.Equal(a, b) {
		return true
	}
	x, ok1 := decodeNum(a)
	y, ok2 := decodeNum(b)
	return ok1 && ok2 && reflect.DeepEqual(x, y)
}

func decodeNum(raw []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	return normNum(v), true
}

func normNum(v any) any {
	switch t := v.(type) {
	case json.Number:
		if r, ok := new(big.Rat).SetString(t.String()); ok {
			return r.RatString()
		}
		return t.String()
	case []any:
		for i := range t {
			t[i] = normNum(t[i])
		}
	case map[string]any:
		for k := range t {
			t[k] = normNum(t[k])
		}
	}
	return v
}

func (g *merger) changed(side map[Path]PathValue, p Path) bool {
	bv, bok := get(g.pb, p)
	sv, sok := get(side, p)
	return !sameValue(bv, sv, bok, sok)
}

func (g *merger) set(p Path, side map[Path]PathValue) {
	if v, ok := side[p]; ok {
		g.out[p] = v
	} else {
		delete(g.out, p)
	}
}

func (g *merger) conflict(kind string, p Path) {
	c := Conflict{Kind: kind, Path: p}
	c.Base, _ = get(g.pb, p)
	c.Theirs, _ = get(g.ph, p)
	c.Mine, _ = get(g.pm, p)
	g.conflicts = append(g.conflicts, c)
}

// paths is the per-path rule: one side changed → take it; both equal → take it; both changed to
// different values → conflict, mine kept. A position both sides moved is mine, never a conflict. Orders wait for orders().
func (g *merger) paths() {
	for _, p := range g.union() {
		if isOrder(g.pb, p) || isOrder(g.ph, p) || isOrder(g.pm, p) {
			continue
		}
		hv, hok := get(g.ph, p)
		mv, mok := get(g.pm, p)
		switch {
		case (g.pm[p].Position || g.ph[p].Position) && g.changed(g.pm, p) && g.changed(g.ph, p):
			if mok {
				g.set(p, g.pm)
			} else {
				g.set(p, g.ph)
			}
		case sameValue(hv, mv, hok, mok), !g.changed(g.pm, p):
			g.set(p, g.ph)
		case !g.changed(g.ph, p):
			g.set(p, g.pm)
		default:
			g.conflict(ConflictValue, p)
			g.set(p, g.pm)
		}
	}
}

func isOrder(m map[Path]PathValue, p Path) bool { return m[p].Order }

// dropConflicts removes the conflicts under the node or blueprint of e, which one structural conflict
// replaces.
func (g *merger) dropConflicts(within func(Path) bool) {
	g.conflicts = slices.DeleteFunc(g.conflicts, func(c Conflict) bool { return within(c.Path) })
}

// copyFrom replaces every path within from with side's.
func (g *merger) copyFrom(side map[Path]PathValue, within func(Path) bool) {
	for p := range g.out {
		if within(p) {
			delete(g.out, p)
		}
	}
	for p, v := range side {
		if within(p) {
			g.out[p] = v
		}
	}
}

// changedWithin lists the paths within that side changed, positions aside.
func (g *merger) changedWithin(side map[Path]PathValue, within func(Path) bool) []Path {
	var out []Path
	for _, p := range g.union() {
		if within(p) && !g.pb[p].Position && !side[p].Position && g.changed(side, p) {
			out = append(out, p)
		}
	}
	return out
}

// deleted reports a delete-versus-change at every path the keeping side changed.
func (g *merger) deleted(ps []Path) {
	for _, p := range ps {
		g.conflict(ConflictDeleted, p)
	}
}

func inBlueprint(k string) func(Path) bool {
	return func(p Path) bool { return p.Folder == "" && p.Blueprint == k }
}

func inNode(k, id string) func(Path) bool {
	return func(p Path) bool { return p.Folder == "" && p.Blueprint == k && p.Node == id }
}

// blueprints settles a blueprint deleted on one side: deleted when the other side left it alone, a
// conflict keeping the other side's copy when it changed it.
func (g *merger) blueprints() {
	for _, k := range keysOf(g.b, g.h, g.m) {
		ex := Path{Blueprint: k, Field: FieldName}
		_, inB := g.pb[ex]
		_, inH := g.ph[ex]
		_, inM := g.pm[ex]
		if !inB || inH == inM {
			continue
		}
		keep, keeper := g.ph, inH
		if inM {
			keep, keeper = g.pm, inM
		}
		within := inBlueprint(k)
		g.settled[k] = true
		g.dropConflicts(within)
		if ch := g.changedWithin(keep, within); keeper && len(ch) > 0 {
			g.deleted(ch)
			g.copyFrom(keep, within)
			continue
		}
		g.copyFrom(map[Path]PathValue{}, within)
	}
}

// nodes does the same for nodes, in blueprints both sides kept. A node's edges are its paths.
func (g *merger) nodes() {
	type nk struct{ bp, id string }
	seen := map[nk]bool{}
	for _, p := range g.union() {
		if p.Node == "" || p.Port != "" || p.Field != FieldKind || seen[nk{p.Blueprint, p.Node}] {
			continue
		}
		seen[nk{p.Blueprint, p.Node}] = true
		if _, ok := g.out[Path{Blueprint: p.Blueprint, Field: FieldName}]; !ok || g.settled[p.Blueprint] {
			continue
		}
		_, inB := g.pb[p]
		_, inH := g.ph[p]
		_, inM := g.pm[p]
		if !inB || inH == inM {
			continue
		}
		keep := g.ph
		if inM {
			keep = g.pm
		}
		within := inNode(p.Blueprint, p.Node)
		g.dropConflicts(within)
		if ch := g.changedWithin(keep, within); len(ch) > 0 {
			g.deleted(ch)
			g.copyFrom(keep, within)
			continue
		}
		g.copyFrom(map[Path]PathValue{}, within)
	}
}

// orders merges the item order of lists kept by ID: base items in the order of the side that reordered
// them (both did, differently → conflict, mine), then the items theirs added, then mine.
func (g *merger) orders() {
	for _, p := range g.union() {
		if !isOrder(g.pb, p) && !isOrder(g.ph, p) && !isOrder(g.pm, p) {
			continue
		}
		if !g.orderable(p) {
			g.wholeList(p)
			continue
		}
		if _, ok := g.out[p.ExistencePath()]; !ok {
			delete(g.out, p)
			continue
		}
		bo, ho, mo := ids(g.pb, p), ids(g.ph, p), ids(g.pm, p)
		alive := func(id string) bool {
			_, ok := g.out[Path{Blueprint: p.Blueprint, Node: p.Node, Field: p.Field + "/" + id}]
			return ok
		}
		hRe, mRe := reordered(bo, ho), reordered(bo, mo)
		lead := bo
		switch {
		case hRe && mRe:
			if !slices.Equal(common(ho, bo, mo), common(mo, bo, ho)) {
				g.conflict(ConflictOrder, p)
			}
			lead = mo
		case mRe:
			lead = mo
		case hRe:
			lead = ho
		}
		var out []string
		add := func(id string) {
			if alive(id) && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		for _, id := range lead {
			if slices.Contains(bo, id) {
				add(id)
			}
		}
		for _, id := range bo {
			add(id)
		}
		for _, id := range ho {
			add(id)
		}
		for _, id := range mo {
			add(id)
		}
		if out == nil {
			out = []string{}
		}
		g.out[p] = PathValue{Value: canon(out), Order: true}
	}
}

// orderable: every side that has the path keeps it as an order. When one side holds the list whole
// (an item without an ID), the list is one path for all three.
func (g *merger) orderable(p Path) bool {
	for _, m := range []map[Path]PathValue{g.pb, g.ph, g.pm} {
		if v, ok := m[p]; ok && !v.Order {
			return false
		}
	}
	return true
}

func (g *merger) wholeList(p Path) {
	whole := func(m map[Path]PathValue) map[Path]PathValue {
		out := map[Path]PathValue{}
		if v, ok := m[p]; ok && !v.Order {
			out[p] = v
			return out
		}
		if _, ok := m[p]; !ok {
			return out
		}
		out[p] = PathValue{Value: g.assembleList(m, p)}
		return out
	}
	wb, wh, wm := whole(g.pb), whole(g.ph), whole(g.pm)
	for q := range g.out {
		if q.Blueprint == p.Blueprint && q.Node == p.Node && strings.HasPrefix(q.Field, p.Field+"/") {
			delete(g.out, q)
		}
	}
	g.dropConflicts(func(q Path) bool {
		return q.Folder == "" && q.Blueprint == p.Blueprint && q.Node == p.Node && strings.HasPrefix(q.Field, p.Field+"/")
	})
	hv, hok := get(wh, p)
	mv, mok := get(wm, p)
	bv, bok := get(wb, p)
	switch {
	case sameValue(hv, mv, hok, mok), sameValue(bv, mv, bok, mok):
		g.set(p, wh)
	case sameValue(bv, hv, bok, hok):
		g.set(p, wm)
	default:
		c := Conflict{Kind: ConflictValue, Path: p, Base: bv, Theirs: hv, Mine: mv}
		g.conflicts = append(g.conflicts, c)
		g.set(p, wm)
	}
}

// assembleList is a list kept by ID back as one JSON array.
func (g *merger) assembleList(m map[Path]PathValue, p Path) json.RawMessage {
	items := []json.RawMessage{}
	for _, id := range ids(m, p) {
		if v, ok := m[Path{Blueprint: p.Blueprint, Node: p.Node, Field: p.Field + "/" + id}]; ok {
			items = append(items, v.Value)
		}
	}
	b, _ := json.Marshal(items)
	return canonRaw(b)
}

func ids(m map[Path]PathValue, p Path) []string {
	var out []string
	if v, ok := m[p]; ok {
		_ = json.Unmarshal(v.Value, &out)
	}
	return out
}

// common is a's items that are also in b and c, in a's order.
func common(a, b, c []string) []string {
	var out []string
	for _, id := range a {
		if slices.Contains(b, id) && slices.Contains(c, id) {
			out = append(out, id)
		}
	}
	return out
}

func reordered(base, side []string) bool {
	return !slices.Equal(common(base, side, side), common(side, base, base))
}

// prune drops paths whose node or blueprint no longer exists: positions taken from mine, edges out of a
// deleted node.
func (g *merger) prune() {
	for p := range g.out {
		if p.Folder != "" {
			continue
		}
		if _, ok := g.out[Path{Blueprint: p.Blueprint, Field: FieldName}]; !ok {
			delete(g.out, p)
			continue
		}
		if p.Node != "" {
			if _, ok := g.out[Path{Blueprint: p.Blueprint, Node: p.Node, Field: FieldKind}]; !ok {
				delete(g.out, p)
			}
		}
	}
}

// edgeTargets: an edge one side set to a node the other side deleted is a conflict; the deleted node comes
// back as it was in the base. Other edges left pointing nowhere are dropped.
func (g *merger) edgeTargets() {
	for _, p := range SortedPaths(g.out) {
		if p.Port == "" {
			continue
		}
		var to string
		_ = json.Unmarshal(g.out[p].Value, &to)
		target := Path{Blueprint: p.Blueprint, Node: to, Field: FieldKind}
		if _, ok := g.out[target]; ok {
			continue
		}
		_, inB := g.pb[target]
		_, inH := g.ph[target]
		_, inM := g.pm[target]
		mineSet := g.changed(g.pm, p) && inM
		theirsSet := g.changed(g.ph, p) && inH
		if inB && (mineSet && !inH || theirsSet && !inM) {
			g.conflict(ConflictEdgeTarget, p)
			g.copyFrom(g.pb, inNode(p.Blueprint, to))
			continue
		}
		delete(g.out, p)
	}
}

// callees: a call one side added or changed to a sub blueprint the other side deleted is a conflict; the
// sub blueprint comes back as it was in the base.
func (g *merger) callees() {
	for _, p := range SortedPaths(g.out) {
		if p.Blueprint != MainKey || p.Node == "" || p.Field != "config/blueprint" {
			continue
		}
		if kind, _ := get(g.out, Path{Blueprint: p.Blueprint, Node: p.Node, Field: FieldKind}); string(kind) != strconv.Quote(nodes.KindCallBlueprint) {
			continue
		}
		var key string
		_ = json.Unmarshal(g.out[p].Value, &key)
		ex := Path{Blueprint: key, Field: FieldName}
		if _, ok := g.out[ex]; ok {
			continue
		}
		_, inB := g.pb[ex]
		_, inH := g.ph[ex]
		_, inM := g.pm[ex]
		if inB && (g.changed(g.pm, p) && !inH || g.changed(g.ph, p) && !inM) {
			g.conflict(ConflictCallee, p)
			g.copyFrom(g.pb, inBlueprint(key))
		}
	}
}

func keysOf(sets ...Set) []string {
	seen := map[string]bool{}
	for _, s := range sets {
		for k := range s.Blueprints {
			seen[k] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// build turns the merged paths back into a Set based on h.
func (g *merger) build() Set {
	out := Set{Base: g.h.Base, Folders: map[string]string{}, Blueprints: map[string]SetBlueprint{}}
	byBP := map[string]map[Path]PathValue{}
	for p, v := range g.out {
		if p.Folder != "" {
			var name string
			_ = json.Unmarshal(v.Value, &name)
			out.Folders[p.Folder] = name
			continue
		}
		if byBP[p.Blueprint] == nil {
			byBP[p.Blueprint] = map[Path]PathValue{}
		}
		byBP[p.Blueprint][p] = v
	}
	for k, ps := range byBP {
		if sb, ok := g.h.Blueprints[k]; ok && samePaths(ps, blueprintPaths(g.ph, k)) {
			out.Blueprints[k] = sb
			continue
		}
		if sb, ok := g.m.Blueprints[k]; ok && samePaths(ps, blueprintPaths(g.pm, k)) {
			out.Blueprints[k] = sb
			continue
		}
		out.Blueprints[k] = g.buildBlueprint(k, ps)
	}
	return out
}

func blueprintPaths(m map[Path]PathValue, k string) map[Path]PathValue {
	out := map[Path]PathValue{}
	for p, v := range m {
		if p.Folder == "" && p.Blueprint == k {
			out[p] = v
		}
	}
	return out
}

func samePaths(a, b map[Path]PathValue) bool {
	if len(a) != len(b) {
		return false
	}
	for p, v := range a {
		w, ok := b[p]
		if !ok || !sameValue(v.Value, w.Value, true, true) {
			return false
		}
	}
	return true
}

func (g *merger) buildBlueprint(k string, ps map[Path]PathValue) SetBlueprint {
	var sb SetBlueprint
	_ = json.Unmarshal(ps[Path{Blueprint: k, Field: FieldName}].Value, &sb.Name)
	if v, ok := ps[Path{Blueprint: k, Field: FieldFolder}]; ok {
		_ = json.Unmarshal(v.Value, &sb.Folder)
	}
	sides := []SetBlueprint{g.h.Blueprints[k], g.m.Blueprints[k], g.b.Blueprints[k]}
	sb.Graph = Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{}, Edges: []Edge{}}
	for _, s := range []SetBlueprint{sides[1], sides[0]} {
		if s.Graph.Schema != 0 {
			sb.Graph.Schema = s.Graph.Schema
			break
		}
	}
	var order []string
	var edgeOrder []Path
	for _, s := range sides {
		for _, n := range s.Graph.Nodes {
			if !slices.Contains(order, n.ID) {
				order = append(order, n.ID)
			}
		}
		for _, e := range s.Graph.Edges {
			p := Path{Blueprint: k, Node: e.From, Port: e.Port}
			if !slices.Contains(edgeOrder, p) {
				edgeOrder = append(edgeOrder, p)
			}
		}
	}
	for _, id := range order {
		if _, ok := ps[Path{Blueprint: k, Node: id, Field: FieldKind}]; !ok {
			continue
		}
		var src *GraphNode
		for _, s := range sides {
			if i := slices.IndexFunc(s.Graph.Nodes, func(n GraphNode) bool { return n.ID == id }); i >= 0 {
				src = &s.Graph.Nodes[i]
				break
			}
		}
		sb.Graph.Nodes = append(sb.Graph.Nodes, buildNode(k, id, ps, src))
	}
	for _, p := range edgeOrder {
		v, ok := ps[p]
		if !ok {
			continue
		}
		var to string
		_ = json.Unmarshal(v.Value, &to)
		sb.Graph.Edges = append(sb.Graph.Edges, Edge{From: p.Node, Port: p.Port, To: to})
	}
	return sb
}

func buildNode(k, id string, ps map[Path]PathValue, src *GraphNode) GraphNode {
	at := func(f string) Path { return Path{Blueprint: k, Node: id, Field: f} }
	str := func(f string) string {
		var s string
		if v, ok := ps[at(f)]; ok {
			_ = json.Unmarshal(v.Value, &s)
		}
		return s
	}
	n := GraphNode{ID: id, Kind: str(FieldKind), Ref: str(FieldRef), Name: str(FieldName), Description: str(FieldDescription)}
	if v, ok := ps[at(FieldPos)]; ok {
		_ = json.Unmarshal(v.Value, &n.Pos)
	}
	cfg := map[string]json.RawMessage{}
	var whole json.RawMessage
	for p, v := range ps {
		if p.Node != id || p.Port != "" {
			continue
		}
		switch {
		case strings.HasPrefix(p.Field, "inputs/"):
			var in nodes.Input
			if json.Unmarshal(v.Value, &in) == nil {
				if n.Inputs == nil {
					n.Inputs = map[string]nodes.Input{}
				}
				n.Inputs[strings.TrimPrefix(p.Field, "inputs/")] = in
			}
		case p.Field == "config":
			whole = v.Value
		case strings.HasPrefix(p.Field, "config/"):
			rest := strings.TrimPrefix(p.Field, "config/")
			if strings.Contains(rest, "/") {
				continue
			}
			if v.Order {
				items := []json.RawMessage{}
				for _, item := range ids(ps, p) {
					if iv, ok := ps[at(p.Field+"/"+item)]; ok {
						items = append(items, iv.Value)
					}
				}
				b, _ := json.Marshal(items)
				cfg[rest] = b
				continue
			}
			cfg[rest] = v.Value
		}
	}
	switch {
	case whole != nil:
		n.Config = whole
	case len(cfg) > 0 || (src != nil && len(bytes.TrimSpace(src.Config)) > 0):
		b, _ := json.Marshal(cfg)
		n.Config = canonRaw(b)
	}
	return n
}

// tidyMine is §3.1: my new node IDs taken in h get new random IDs, my new refs taken in h get the next
// free number of their kind (and my references to them follow), and my new sub blueprints named like one
// in h get "(2)", "(3)", ….
func tidyMine(b, h, m Set) (Set, []Renamed) {
	out := Set{Base: m.Base, Folders: m.Folders, Blueprints: make(map[string]SetBlueprint, len(m.Blueprints))}
	var renamed []Renamed
	for _, k := range m.Keys() {
		sb := m.Blueprints[k]
		hb, inH := h.Blueprints[k]
		if !inH {
			out.Blueprints[k] = sb
			continue
		}
		bb := b.Blueprints[k]
		inBase := func(id string) bool {
			return slices.ContainsFunc(bb.Graph.Nodes, func(n GraphNode) bool { return n.ID == id })
		}
		g := copyGraph(sb.Graph)
		ids := tidyNodeIDs(k, &g, hb.Graph, inBase)
		refs := tidyRefs(k, &g, hb.Graph, inBase)
		if len(ids)+len(refs) > 0 {
			sb.Graph = g
			sb.VersionID = nil
		}
		renamed = append(renamed, ids...)
		renamed = append(renamed, refs...)
		out.Blueprints[k] = sb
	}
	renamed = append(renamed, tidyNames(b, h, &out)...)
	return out, renamed
}

// tidyNodeIDs gives my new nodes whose ID h also has a new random ID, edges following.
func tidyNodeIDs(k string, g *Graph, hg Graph, inBase func(string) bool) []Renamed {
	var renamed []Renamed
	taken := map[string]bool{}
	for _, n := range hg.Nodes {
		taken[n.ID] = true
	}
	for _, n := range g.Nodes {
		taken[n.ID] = true
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if inBase(n.ID) || !slices.ContainsFunc(hg.Nodes, func(x GraphNode) bool { return x.ID == n.ID }) {
			continue
		}
		from, to := n.ID, newNodeID(taken)
		taken[to] = true
		n.ID = to
		for j := range g.Edges {
			if g.Edges[j].From == from {
				g.Edges[j].From = to
			}
			if g.Edges[j].To == from {
				g.Edges[j].To = to
			}
		}
		renamed = append(renamed, Renamed{Blueprint: k, Kind: RenamedID, Node: to, From: from, To: to})
	}
	return renamed
}

// tidyRefs gives my new nodes whose ref another node of h has the next free ref of their kind, my
// references to them following. It runs after tidyNodeIDs, on the IDs that left.
func tidyRefs(k string, g *Graph, hg Graph, inBase func(string) bool) []Renamed {
	var renamed []Renamed
	refs := map[string]bool{}
	for _, n := range hg.Nodes {
		if n.Ref != "" {
			refs[n.Ref] = true
		}
	}
	for _, n := range g.Nodes {
		if n.Ref != "" {
			refs[n.Ref] = true
		}
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Ref == "" || inBase(n.ID) {
			continue
		}
		if !slices.ContainsFunc(hg.Nodes, func(x GraphNode) bool { return x.Ref == n.Ref && x.ID != n.ID }) {
			continue
		}
		kind, ok := nodes.Get(n.Kind)
		if !ok {
			continue
		}
		from := n.Ref
		to := nextRef(kind.RefPrefix(), refs)
		refs[to] = true
		n.Ref = to
		renameRefs(g, from, to)
		renamed = append(renamed, Renamed{Blueprint: k, Kind: RenamedRef, Node: n.ID, From: from, To: to})
	}
	return renamed
}

func nextRef(prefix string, taken map[string]bool) string {
	for j := 1; ; j++ {
		if c := prefix + strconv.Itoa(j); !taken[c] {
			return c
		}
	}
}

// tidyNames renames my new sub blueprints named like another one in h, in key order.
func tidyNames(b, h Set, out *Set) []Renamed {
	var renamed []Renamed
	names := map[string]bool{}
	for _, hb := range h.Blueprints {
		names[hb.Name] = true
	}
	for _, k := range out.Keys() {
		if _, inH := h.Blueprints[k]; inH {
			continue
		}
		if _, inB := b.Blueprints[k]; inB {
			continue
		}
		sb := out.Blueprints[k]
		if !names[sb.Name] {
			names[sb.Name] = true
			continue
		}
		from := sb.Name
		sb.Name = freeName(from, names)
		names[sb.Name] = true
		out.Blueprints[k] = sb
		renamed = append(renamed, Renamed{Blueprint: k, Kind: RenamedName, From: from, To: sb.Name})
	}
	return renamed
}

func freeName(from string, taken map[string]bool) string {
	for i := 2; ; i++ {
		suffix := "(" + strconv.Itoa(i) + ")"
		if c := cutName(from, MaxName-utf8.RuneCountInString(suffix)) + suffix; !taken[c] {
			return c
		}
	}
}

func cutName(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

const nodeIDChars = "abcdefghijklmnopqrstuvwxyz0123456789"

func newNodeID(taken map[string]bool) string {
	for {
		var b [6]byte
		for i := range b {
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(nodeIDChars))))
			if err != nil {
				panic(fmt.Sprintf("blueprint: random node ID: %v", err))
			}
			b[i] = nodeIDChars[n.Int64()]
		}
		if id := string(b[:]); !taken[id] {
			return id
		}
	}
}

// renameRefs renames ref from to to in the expressions and templates of every node of g, by syntax tree:
// text, string constants and longer names with the same prefix stay. A text that does not parse is left
// alone; the check reports it either way.
func renameRefs(g *Graph, from, to string) {
	for i := range g.Nodes {
		n := &g.Nodes[i]
		kind, ok := nodes.Get(n.Kind)
		if !ok {
			continue
		}
		cfg, errs := kind.ParseConfig(n.Config)
		rc, ok := cfg.(nodes.RefConfig)
		if len(errs) > 0 || !ok {
			continue
		}
		var doc any
		dec := json.NewDecoder(bytes.NewReader(n.Config))
		dec.UseNumber()
		if dec.Decode(&doc) != nil {
			continue
		}
		edited := false
		for _, rt := range rc.RefTexts() {
			out, err := condexpr.RenameRef(rt.Text, from, to, rt.Template)
			if err != nil || out == rt.Text {
				continue
			}
			if setString(doc, strings.Split(rt.Field, "/"), out) {
				edited = true
			}
		}
		if edited {
			if b, err := json.Marshal(doc); err == nil {
				n.Config = b
			}
		}
	}
}

func setString(doc any, path []string, s string) bool {
	if len(path) == 0 {
		return false
	}
	switch d := doc.(type) {
	case map[string]any:
		if len(path) == 1 {
			if _, ok := d[path[0]].(string); ok {
				d[path[0]] = s
				return true
			}
			return false
		}
		return setString(d[path[0]], path[1:], s)
	case []any:
		i, err := strconv.Atoi(path[0])
		if err != nil || i < 0 || i >= len(d) {
			return false
		}
		if len(path) == 1 {
			if _, ok := d[i].(string); ok {
				d[i] = s
				return true
			}
			return false
		}
		return setString(d[i], path[1:], s)
	}
	return false
}
