package blueprint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/madousho-ai/madoumaki/internal/store"
)

const (
	ChangeAdded   = "added"
	ChangeRemoved = "removed"
	ChangeChanged = "changed"
)

// FieldChange is one path that differs; Before or After is nil where the path is absent.
type FieldChange struct {
	Field    string          `json:"field"`
	Before   json.RawMessage `json:"before,omitempty"`
	After    json.RawMessage `json:"after,omitempty"`
	Position bool            `json:"position,omitempty"`
	Order    bool            `json:"order,omitempty"`
}

type NodeDiff struct {
	ID     string        `json:"id"`
	Kind   string        `json:"kind"`
	Change string        `json:"change"`
	Fields []FieldChange `json:"fields"`
}

type EdgeDiff struct {
	From   string `json:"from"`
	Port   string `json:"port"`
	Change string `json:"change"`
	// Before and After are the target node IDs; "" where the edge is absent.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

type BlueprintDiff struct {
	Key    string `json:"key"`
	Change string `json:"change"`
	// Fields are the blueprint's own paths: name and folder.
	Fields []FieldChange `json:"fields"`
	Nodes  []NodeDiff    `json:"nodes"`
	Edges  []EdgeDiff    `json:"edges"`
}

type FolderDiff struct {
	Key    string `json:"key"`
	Change string `json:"change"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

type SetDiff struct {
	Folders    []FolderDiff    `json:"folders"`
	Blueprints []BlueprintDiff `json:"blueprints"`
}

func change(before, after bool) string {
	switch {
	case !before:
		return ChangeAdded
	case !after:
		return ChangeRemoved
	}
	return ChangeChanged
}

func rawString(v json.RawMessage) string {
	var s string
	_ = json.Unmarshal(v, &s)
	return s
}

// DiffSets compares two sets path by path, with the same paths a merge uses.
// Only what differs is listed; the order is stable.
func DiffSets(before, after Set) SetDiff {
	a, b := Paths(before), Paths(after)
	all := map[Path]PathValue{}
	maps.Copy(all, a)
	maps.Copy(all, b)
	out := SetDiff{Folders: []FolderDiff{}, Blueprints: []BlueprintDiff{}}
	bps := map[string]*BlueprintDiff{}
	nodesOf := map[[2]string]*NodeDiff{}
	bp := func(key string) *BlueprintDiff {
		if d, ok := bps[key]; ok {
			return d
		}
		_, inA := a[Path{Blueprint: key, Field: FieldName}]
		_, inB := b[Path{Blueprint: key, Field: FieldName}]
		d := &BlueprintDiff{Key: key, Change: change(inA, inB), Fields: []FieldChange{}, Nodes: []NodeDiff{}, Edges: []EdgeDiff{}}
		bps[key] = d
		return d
	}
	for _, p := range SortedPaths(all) {
		x, inA := a[p]
		y, inB := b[p]
		if inA && inB && bytes.Equal(x.Value, y.Value) {
			continue
		}
		fc := FieldChange{Field: p.Field, Position: all[p].Position, Order: all[p].Order}
		if inA {
			fc.Before = x.Value
		}
		if inB {
			fc.After = y.Value
		}
		switch {
		case p.Folder != "":
			out.Folders = append(out.Folders, FolderDiff{Key: p.Folder, Change: change(inA, inB), Before: rawString(fc.Before), After: rawString(fc.After)})
		case p.Port != "":
			d := bp(p.Blueprint)
			d.Edges = append(d.Edges, EdgeDiff{From: p.Node, Port: p.Port, Change: change(inA, inB), Before: rawString(fc.Before), After: rawString(fc.After)})
		case p.Node != "":
			bp(p.Blueprint)
			k := [2]string{p.Blueprint, p.Node}
			nd, ok := nodesOf[k]
			if !ok {
				kp := Path{Blueprint: p.Blueprint, Node: p.Node, Field: FieldKind}
				ka, hasA := a[kp]
				kb, hasB := b[kp]
				kind := ka.Value
				if hasB {
					kind = kb.Value
				}
				nd = &NodeDiff{ID: p.Node, Kind: rawString(kind), Change: change(hasA, hasB), Fields: []FieldChange{}}
				nodesOf[k] = nd
			}
			nd.Fields = append(nd.Fields, fc)
		default:
			d := bp(p.Blueprint)
			d.Fields = append(d.Fields, fc)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(bps)) {
		d := bps[k]
		for _, nk := range sortedNodeKeys(nodesOf, k) {
			d.Nodes = append(d.Nodes, *nodesOf[nk])
		}
		out.Blueprints = append(out.Blueprints, *d)
	}
	return out
}

func sortedNodeKeys(m map[[2]string]*NodeDiff, blueprint string) [][2]string {
	var out [][2]string
	for k := range m {
		if k[0] == blueprint {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(x, y [2]string) int {
		switch {
		case x[1] < y[1]:
			return -1
		case x[1] > y[1]:
			return 1
		}
		return 0
	})
	return out
}

type CommitDiff struct {
	SetDiff

	Commit HeadView
	// Parent is the first parent; ParentGone is set when it was removed by GC,
	// in which case the diff is against an empty set like a first commit's.
	Parent     *int64
	ParentGone bool
}

// Diff compares a commit with its first parent. A first commit is compared
// with the set of a group that never committed.
func (s *Service) Diff(ctx context.Context, groupID, commitID int64) (*CommitDiff, error) {
	db := s.o.DB
	lc, err := loadCommit(ctx, db, groupID, commitID)
	if err != nil {
		return nil, err
	}
	hv, err := s.headView(ctx, db, groupID, lc)
	if err != nil {
		return nil, err
	}
	out := &CommitDiff{Commit: *hv, Parent: lc.commit.ParentID}
	before := EmptySet()
	if p := lc.commit.ParentID; p != nil {
		pc, err := loadCommit(ctx, db, groupID, *p)
		switch {
		case errors.Is(err, store.ErrNotFound):
			out.ParentGone = true
			before = Set{Folders: map[string]string{}, Blueprints: map[string]SetBlueprint{}}
		case err != nil:
			return nil, err
		default:
			before = pc.set
		}
	}
	out.SetDiff = DiffSets(before, lc.set)
	return out, nil
}
