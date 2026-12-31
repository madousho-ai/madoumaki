package nodes

import (
	"fmt"
	"reflect"
	"sort"
	"testing"
)

type prefillCell struct {
	Kind, Event, Input string
	Ref                string
}

// graph.md §3.2, one row per kind × event × data input; Ref "" means the data
// input is left empty. The table says nothing for ban, kick and mute on a join
// request; evt.applicant there is the decided default. delete_message and the
// join request actions only have the event that carries their entity: on
// any other event the row's path would not resolve.
var prefillCells = []prefillCell{
	{"decision", "message", "material", "evt.message"},
	{"decision", "member_join", "material", "evt.member_join"},
	{"decision", "join_request", "material", "evt.join_request"},

	{"record_sink", "message", "subject", ""},
	{"record_sink", "member_join", "subject", ""},
	{"record_sink", "join_request", "subject", ""},

	{"delete_message", "message", "message", "evt.message"},
	{"delete_message", "member_join", "message", ""},
	{"delete_message", "join_request", "message", ""},

	{"ban", "message", "participant", "evt.sender"},
	{"ban", "member_join", "participant", "evt.member"},
	{"ban", "join_request", "participant", "evt.applicant"},
	{"kick", "message", "participant", "evt.sender"},
	{"kick", "member_join", "participant", "evt.member"},
	{"kick", "join_request", "participant", "evt.applicant"},
	{"mute", "message", "participant", "evt.sender"},
	{"mute", "member_join", "participant", "evt.member"},
	{"mute", "join_request", "participant", "evt.applicant"},

	{"approve_join_request", "message", "join_request", ""},
	{"approve_join_request", "member_join", "join_request", ""},
	{"approve_join_request", "join_request", "join_request", "evt.join_request"},
	{"decline_join_request", "message", "join_request", ""},
	{"decline_join_request", "member_join", "join_request", ""},
	{"decline_join_request", "join_request", "join_request", "evt.join_request"},

	{"send_message", "message", "@mention", ""},
	{"send_message", "member_join", "@mention", ""},
	{"send_message", "join_request", "@mention", ""},
	{"send_message", "message", "@reply", ""},
	{"send_message", "member_join", "@reply", ""},
	{"send_message", "join_request", "@reply", ""},

	{"dm_admins", "message", "@about", ""},
	{"dm_admins", "member_join", "@about", ""},
	{"dm_admins", "join_request", "@about", ""},
}

func TestPrefillCells(t *testing.T) {
	for _, c := range prefillCells {
		t.Run(c.Kind+"/"+c.Event+"/"+c.Input, func(t *testing.T) {
			k, ok := Get(c.Kind)
			if !ok {
				t.Fatalf("Get(%q) not found", c.Kind)
			}
			// Guards the literal above: a misspelt input name would read as
			// "not prefilled" and pass every empty row.
			var port *Port
			for _, p := range k.Ports(nil) {
				if p.Name == c.Input && p.Kind == PortDataIn {
					port = &p
				}
			}
			if port == nil {
				t.Fatalf("%s has no data input %q", c.Kind, c.Input)
			}
			info, _ := Info(c.Kind)
			if got := info.Prefill[c.Event][c.Input]; got != c.Ref {
				t.Fatalf("Info(%q).Prefill[%q][%q] = %q, want %q", c.Kind, c.Event, c.Input, got, c.Ref)
			}
		})
	}
}

// An entry with an empty reference is not the same as leaving the input out:
// the editor would write {"ref": ""} into the node's inputs, which Bind rejects
// as unknown_value. So the table holds no such entries, and no prefill on kinds
// or events §3.2 does not list.
func TestPrefillHasNoOtherEntries(t *testing.T) {
	want := []prefillCell{
		{"approve_join_request", "join_request", "join_request", "evt.join_request"},
		{"ban", "join_request", "participant", "evt.applicant"},
		{"ban", "member_join", "participant", "evt.member"},
		{"ban", "message", "participant", "evt.sender"},
		{"decision", "join_request", "material", "evt.join_request"},
		{"decision", "member_join", "material", "evt.member_join"},
		{"decision", "message", "material", "evt.message"},
		{"decline_join_request", "join_request", "join_request", "evt.join_request"},
		{"delete_message", "message", "message", "evt.message"},
		{"kick", "join_request", "participant", "evt.applicant"},
		{"kick", "member_join", "participant", "evt.member"},
		{"kick", "message", "participant", "evt.sender"},
		{"mute", "join_request", "participant", "evt.applicant"},
		{"mute", "member_join", "participant", "evt.member"},
		{"mute", "message", "participant", "evt.sender"},
	}
	got := allPrefill()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("prefill entries of Kinds() =\n  %+v\nwant\n  %+v", got, want)
	}
}

// Every prefilled reference must bind cleanly where it is placed, in the main
// blueprint and in a sub blueprint of the same event kind; otherwise a node
// would show a problem the moment it is dropped.
func TestPrefillBindsCleanly(t *testing.T) {
	cfgs := map[string]string{
		"decision/message":      decisionWith(`["message","sender"]`),
		"decision/member_join":  decisionWith(`["member","join"]`),
		"decision/join_request": decisionWith(`["member","join_request"]`),
		"delete_message":        `{}`,
		"ban":                   `{}`,
		"kick":                  `{}`,
		"mute":                  `{"seconds":60}`,
		"approve_join_request":  `{}`,
		"decline_join_request":  `{}`,
	}
	byNode := map[[2]string]map[string]Input{}
	for _, e := range allPrefill() {
		key := [2]string{e.Kind, e.Event}
		if byNode[key] == nil {
			byNode[key] = map[string]Input{}
		}
		byNode[key][e.Input] = Input{Ref: e.Ref}
	}
	if len(byNode) != 15 {
		t.Fatalf("prefilled (kind, event) pairs = %d, want 15", len(byNode))
	}
	none := []gotErr{}
	for key, inputs := range byNode {
		kind, event := key[0], key[1]
		raw, ok := cfgs[kind+"/"+event]
		if !ok {
			raw, ok = cfgs[kind]
		}
		if !ok {
			t.Fatalf("no config for %s on %s", kind, event)
		}
		for _, ctx := range []ParseContext{mainCtx(event), subCtx(event)} {
			t.Run(fmt.Sprintf("%s/%s/sub=%v", kind, event, ctx.InSub), func(t *testing.T) {
				got := flat(Bind(kind, parseCfg(t, kind, raw), ctx, inputs))
				if !reflect.DeepEqual(got, none) {
					t.Fatalf("Bind(%s, %+v, %+v) = %+v, want none", kind, ctx, inputs, got)
				}
			})
		}
	}
}

func allPrefill() []prefillCell {
	out := []prefillCell{}
	for _, k := range Kinds() {
		for event, inputs := range k.Prefill {
			for input, ref := range inputs {
				out = append(out, prefillCell{k.Name, event, input, ref})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Event != b.Event {
			return a.Event < b.Event
		}
		return a.Input < b.Input
	})
	return out
}
