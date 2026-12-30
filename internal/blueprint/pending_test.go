package blueprint

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"a name with punctuation is valid", "删广告-v2", ""},
		{"32 characters is the maximum", strings.Repeat("广", 32), ""},
		{"33 characters is too long", strings.Repeat("a", 33), "too_long"},
		{"a space is invalid", "a b", "invalid_chars"},
		{"a tab is invalid", "a\tb", "invalid_chars"},
		{"invalid UTF-8 is invalid", "a\xff", "invalid_chars"},
		{"empty is required", "", "required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ValidName(c.in); got != c.want {
				t.Fatalf("ValidName(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func sendGraph(configs ...[2]string) Graph {
	g := Graph{Schema: GraphSchemaVersion, Nodes: []GraphNode{}, Edges: []Edge{}}
	for _, c := range configs {
		g.Nodes = append(g.Nodes, GraphNode{ID: c[0], Kind: "send_message", Ref: "a_" + c[0], Name: c[0], Config: json.RawMessage(c[1])})
	}
	return g
}

func TestPendingAfterSave(t *testing.T) {
	before := sendGraph([2]string{"h", `{"text":"h"}`}, [2]string{"m", `{"text":"old"}`})
	mChanged := sendGraph([2]string{"h", `{"text":"h"}`}, [2]string{"m", `{"text":"new"}`})
	hDeleted := sendGraph([2]string{"m", `{"text":"old"}`})
	cases := []struct {
		name        string
		prev        *Graph
		prevPending []string
		next        Graph
		who         Saver
		want        []string
	}{
		{"a group admin changing m holds m", &before, nil, mChanged, SaverAdminHeld, []string{"m"}},
		{"a group admin changing m keeps what was already held", &before, []string{"h"}, mChanged, SaverAdminHeld, []string{"h", "m"}},
		{"the owner changing a held m releases it", &before, []string{"m"}, mChanged, SaverOwner, []string{}},
		{"the owner changing m leaves another held node held", &before, []string{"h", "m"}, mChanged, SaverOwner, []string{"h"}},
		{"with delegation on a group admin changing m holds nothing new", &before, []string{"h"}, mChanged, SaverAdminFree, []string{"h"}},
		{"a deleted node leaves the held list", &before, []string{"h", "m"}, hDeleted, SaverAdminHeld, []string{"m"}},
		{"saving without changes keeps the held list", &before, []string{"m"}, before, SaverAdminHeld, []string{"m"}},
		{"a group admin creating a blueprint holds every send node", nil, nil, before, SaverAdminHeld, []string{"h", "m"}},
		{"the held list is sorted by node id", nil, nil,
			sendGraph([2]string{"e", `{}`}, [2]string{"d", `{}`}, [2]string{"c", `{}`}, [2]string{"b", `{}`}, [2]string{"a", `{}`}),
			SaverAdminHeld, []string{"a", "b", "c", "d", "e"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := PendingAfterSave(c.prev, c.prevPending, c.next, c.who)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("PendingAfterSave = %#v, want %#v", got, c.want)
			}
		})
	}
}
