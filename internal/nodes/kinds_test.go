package nodes

import (
	"reflect"
	"sort"
	"testing"
)

type kindRow struct {
	Name      string
	Placement string
	Macro     bool
}

// graph.md §2. The order of the table is not specified there, so rows are
// compared sorted by name.
func TestKindsTable(t *testing.T) {
	want := []kindRow{
		{"add_labels", "both", false},
		{"approve_join_request", "both", false},
		{"ban", "both", false},
		{"call_blueprint", "main", false},
		{"condition", "both", false},
		{"decision", "both", false},
		{"decline_join_request", "both", false},
		{"delete_message", "both", false},
		{"dm_admins", "both", false},
		{"event_source", "main", false},
		{"kick", "both", false},
		{"kv_read", "both", false},
		{"kv_write", "both", false},
		{"mute", "both", false},
		{"quick_condition", "both", true},
		{"record_sink", "both", false},
		{"send_message", "both", false},
		{"start", "sub", false},
		{"stop", "sub", false},
		{"switch", "both", true},
	}
	var got []kindRow
	for _, k := range Kinds() {
		got = append(got, kindRow{k.Name, k.Placement, k.Macro})
	}
	sort.Slice(got, func(i, j int) bool { return got[i].Name < got[j].Name })
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Kinds() =\n  %+v\nwant\n  %+v", got, want)
	}
}

func TestInfo(t *testing.T) {
	cases := []struct {
		name   string
		kind   string
		want   kindRow
		wantOK bool
	}{
		{"a sub-only kind", "stop", kindRow{"stop", "sub", false}, true},
		{"a macro kind", "switch", kindRow{"switch", "both", true}, true},
		{"an unknown kind", "no_such_kind", kindRow{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			info, ok := Info(c.kind)
			got := kindRow{info.Name, info.Placement, info.Macro}
			if got != c.want || ok != c.wantOK {
				t.Fatalf("Info(%q) = %+v, %v; want %+v, %v", c.kind, got, ok, c.want, c.wantOK)
			}
		})
	}
}

// Every kind of the table has its configuration and execution behind it, so
// Get hands out the implementation of that very kind and All lists them all.
func TestGetFindsTheImplementationOfEveryKind(t *testing.T) {
	kinds := []string{
		"add_labels", "approve_join_request", "ban", "call_blueprint", "condition",
		"decision", "decline_join_request", "delete_message", "dm_admins", "event_source",
		"kick", "kv_read", "kv_write", "mute", "quick_condition",
		"record_sink", "send_message", "start", "stop", "switch",
	}
	for _, kind := range kinds {
		t.Run(kind, func(t *testing.T) {
			k, ok := Get(kind)
			if !ok {
				t.Fatalf("Get(%q) not found", kind)
			}
			if k.Name() != kind {
				t.Fatalf("Get(%q).Name() = %q", kind, k.Name())
			}
		})
	}
	var all []string
	for _, k := range All() {
		all = append(all, k.Name())
	}
	sort.Strings(all)
	if !reflect.DeepEqual(all, kinds) {
		t.Fatalf("All() =\n  %v\nwant\n  %v", all, kinds)
	}
	if k, ok := Get("nosuch"); ok {
		t.Fatalf(`Get("nosuch") = %v, want not found`, k)
	}
}

func TestKindInfoAllowed(t *testing.T) {
	cases := []struct {
		name          string
		kind          string
		inMain, inSub bool
	}{
		{"a main-only kind is allowed in the main blueprint only", "call_blueprint", true, false},
		{"a sub-only kind is allowed in a sub blueprint only", "start", false, true},
		{"a kind for both is allowed in either", "decision", true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			info, ok := Info(c.kind)
			if !ok {
				t.Fatalf("Info(%q) not found", c.kind)
			}
			if got := info.Allowed(false); got != c.inMain {
				t.Errorf("%s Allowed(inSub=false) = %v, want %v", c.kind, got, c.inMain)
			}
			if got := info.Allowed(true); got != c.inSub {
				t.Errorf("%s Allowed(inSub=true) = %v, want %v", c.kind, got, c.inSub)
			}
		})
	}
}
