package blueprint

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
)

// nodeSummary lists a graph's nodes as "id:kind" in document order; the set
// tests only care which nodes exist, not their layout or configuration.
func nodeSummary(g Graph) []string {
	out := []string{}
	for _, n := range g.Nodes {
		out = append(out, n.ID+":"+n.Kind)
	}
	return out
}

func sortedNodeSummary(g Graph) []string {
	out := nodeSummary(g)
	slices.Sort(out)
	return out
}

func edgeSummary(g Graph) []string {
	out := []string{}
	for _, e := range g.Edges {
		out = append(out, e.From+"/"+e.Port+"->"+e.To)
	}
	return out
}

func setKeys(s Set) []string {
	out := []string{}
	for k := range s.Blueprints {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestEmptySetHasOnlyTheMainBlueprintWithThreeEventSources(t *testing.T) {
	s := EmptySet()

	if s.Base != nil {
		t.Fatalf("Base = %d, want nil", *s.Base)
	}
	if len(s.Folders) != 0 {
		t.Fatalf("Folders = %v, want none", s.Folders)
	}
	if got, want := setKeys(s), []string{"main"}; !slices.Equal(got, want) {
		t.Fatalf("blueprint keys = %v, want %v", got, want)
	}
	m := s.Blueprints["main"]
	if m.Folder != "" {
		t.Fatalf("main folder = %q, want none", m.Folder)
	}
	if m.VersionID != nil {
		t.Fatalf("main VersionID = %d, want nil", *m.VersionID)
	}
	if m.Graph.Schema != GraphSchemaVersion {
		t.Fatalf("main schema = %d, want %d", m.Graph.Schema, GraphSchemaVersion)
	}
	want := []string{"message:event_source", "member_join:event_source", "join_request:event_source"}
	if got := nodeSummary(m.Graph); !slices.Equal(got, want) {
		t.Fatalf("main nodes = %v, want %v", got, want)
	}
	if got := edgeSummary(m.Graph); len(got) != 0 {
		t.Fatalf("main edges = %v, want none", got)
	}
}

func TestEmptySetReturnsAFreshValueEachCall(t *testing.T) {
	a := EmptySet()
	a.Blueprints["main"].Graph.Nodes[0].ID = "changed"
	a.Blueprints["k1"] = SetBlueprint{Name: "子"}

	b := EmptySet()
	if got, want := setKeys(b), []string{"main"}; !slices.Equal(got, want) {
		t.Fatalf("second EmptySet keys = %v, want %v", got, want)
	}
	want := []string{"message:event_source", "member_join:event_source", "join_request:event_source"}
	if got := nodeSummary(b.Blueprints["main"].Graph); !slices.Equal(got, want) {
		t.Fatalf("second EmptySet main nodes = %v, want %v", got, want)
	}
}

func graphJSON(nodesAndEdges string) []byte {
	return fmt.Appendf(nil, `{"schema":%d,%s}`, GraphSchemaVersion, nodesAndEdges)
}

func TestDecodeGraphFillsMissingEventSourcesOfTheMainBlueprint(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want []string
	}{
		{
			"only the message source is present",
			graphJSON(`"nodes":[
				{"id":"message","kind":"event_source","ref":"","pos":[0,0],"config":{}},
				{"id":"d1","kind":"delete_message","ref":"a1","pos":[240,0],"config":{},"inputs":{"message":{"ref":"evt.message"}}}
			],"edges":[{"from":"message","port":"out","to":"d1"}]`),
			[]string{"d1:delete_message", "join_request:event_source", "member_join:event_source", "message:event_source"},
		},
		{
			"no node at all",
			graphJSON(`"nodes":[],"edges":[]`),
			[]string{"join_request:event_source", "member_join:event_source", "message:event_source"},
		},
		{
			"nodes and edges keys absent",
			graphJSON(`"x":0`),
			[]string{"join_request:event_source", "member_join:event_source", "message:event_source"},
		},
		{
			"all three present stay as they are",
			graphJSON(`"nodes":[
				{"id":"join_request","kind":"event_source","ref":"","pos":[0,0],"config":{}},
				{"id":"message","kind":"event_source","ref":"","pos":[0,0],"config":{}},
				{"id":"member_join","kind":"event_source","ref":"","pos":[0,0],"config":{}}
			],"edges":[]`),
			[]string{"join_request:event_source", "member_join:event_source", "message:event_source"},
		},
		{
			"a node of another kind holding a source ID is kept, not replaced",
			graphJSON(`"nodes":[
				{"id":"member_join","kind":"delete_message","ref":"a1","pos":[0,0],"config":{}}
			],"edges":[]`),
			[]string{"join_request:event_source", "member_join:delete_message", "message:event_source"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, err := DecodeGraph(c.raw, true)
			if err != nil {
				t.Fatalf("DecodeGraph: %v", err)
			}
			if got := sortedNodeSummary(g); !slices.Equal(got, c.want) {
				t.Fatalf("nodes = %v, want %v", got, c.want)
			}
		})
	}
}

func TestDecodeGraphKeepsTheEdgesOfTheMainBlueprint(t *testing.T) {
	g, err := DecodeGraph(graphJSON(`"nodes":[
		{"id":"message","kind":"event_source","ref":"","pos":[0,0],"config":{}},
		{"id":"d1","kind":"delete_message","ref":"a1","pos":[240,0],"config":{},"inputs":{"message":{"ref":"evt.message"}}}
	],"edges":[{"from":"message","port":"out","to":"d1"}]`), true)
	if err != nil {
		t.Fatalf("DecodeGraph: %v", err)
	}
	if got, want := edgeSummary(g), []string{"message/out->d1"}; !slices.Equal(got, want) {
		t.Fatalf("edges = %v, want %v", got, want)
	}
	if got, want := g.Nodes[1].Inputs["message"].Ref, "evt.message"; got != want {
		t.Fatalf("d1 input message = %q, want %q", got, want)
	}
}

func TestDecodeGraphDoesNotAddEventSourcesToASubBlueprint(t *testing.T) {
	g, err := DecodeGraph(graphJSON(`"nodes":[
		{"id":"st","kind":"start","ref":"","pos":[0,0],"config":{}}
	],"edges":[]`), false)
	if err != nil {
		t.Fatalf("DecodeGraph: %v", err)
	}
	if got, want := nodeSummary(g), []string{"st:start"}; !slices.Equal(got, want) {
		t.Fatalf("nodes = %v, want %v", got, want)
	}
}

func TestDecodeGraphRejectsInvalidJSON(t *testing.T) {
	_, err := DecodeGraph([]byte(`{"schema":`), true)
	if _, ok := errors.AsType[*json.SyntaxError](err); !ok {
		t.Fatalf("DecodeGraph of truncated JSON: err = %v, want a *json.SyntaxError", err)
	}
}
