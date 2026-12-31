package blueprint

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/nodes"
)

func eqWS[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Fatalf("%s:\n got %s\nwant %s", what, g, w)
	}
}

// commits.md §2: an old state that fails the check comes back as a workspace on top of the head.
// It holds every old blueprint with its own name, folder and graph, the old folders, the head as
// base, and deletes the head's sub blueprints the old state does not have; the main blueprint is
// never deleted.
func TestRestoreWorkspaceIsTheOldStateOnTopOfTheHead(t *testing.T) {
	old := sampleSet()
	head := edit(sampleSet(), MainKey, func(b *SetBlueprint) { b.Name = "新主蓝图"; b.Graph = NewMainGraph() })
	head = edit(head, "k1", func(b *SetBlueprint) { b.Name, b.Folder = "改了名", "" })
	head.Folders = map[string]string{"f9": "新文件夹"}
	head.Blueprints["kz"] = SetBlueprint{Name: "后加的", Graph: graphOf([]GraphNode{})}
	head.Blueprints["ka"] = SetBlueprint{Name: "也是后加的", Graph: graphOf([]GraphNode{})}
	base := int64(42)

	ws := restoreWorkspace(old, head, &base)

	want := WorkspaceBody{
		Base: &base,
		Blueprints: map[string]WorkspaceBlueprint{
			MainKey: {Name: "主蓝图", Graph: old.Blueprints[MainKey].Graph},
			"k1":    {Name: "广告检测", Folder: "f1", Graph: old.Blueprints["k1"].Graph},
		},
		Deleted: []string{"ka", "kz"},
		Folders: map[string]string{"f1": "反垃圾"},
	}
	eqWS(t, "workspace", ws, want)
}

// With no head sub blueprints missing from the old state nothing is deleted, and Deleted is an
// empty list rather than null; an old state without the main blueprint still never deletes it.
func TestRestoreWorkspaceDeletesNothingWhenTheHeadHasNoExtraSubBlueprints(t *testing.T) {
	old := sampleSet()
	head := Set{Folders: map[string]string{}, Blueprints: map[string]SetBlueprint{
		MainKey: {Name: DefaultMainName, Graph: NewMainGraph()},
		"k1":    {Name: "x", Graph: graphOf([]GraphNode{gnode("st", nodes.KindStart, "", 0, 0, `{"event":"message"}`)})},
	}}
	ws := restoreWorkspace(old, head, nil)
	eqWS(t, "deleted", ws.Deleted, []string{})
	eqWS(t, "base", ws.Base, (*int64)(nil))
	keys := slices.Sorted(maps.Keys(ws.Blueprints))
	eqWS(t, "keys", keys, []string{"k1", "main"})
	eqWS(t, "k1 graph", ws.Blueprints["k1"].Graph, old.Blueprints["k1"].Graph)

	noMain := Set{Folders: map[string]string{}, Blueprints: map[string]SetBlueprint{"k1": old.Blueprints["k1"]}}
	ws = restoreWorkspace(noMain, sampleSet(), nil)
	eqWS(t, "deleted when the old state lacks main", ws.Deleted, []string{})
}
