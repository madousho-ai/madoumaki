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

// switch and quick_condition only have their table rows so far; Get must not
// hand out a kind that has no configuration or execution behind it.
func TestGetSkipsKindsWithoutImplementation(t *testing.T) {
	cases := []struct {
		kind   string
		wantOK bool
	}{
		{"switch", false},
		{"quick_condition", false},
		{"start", true},
		{"call_blueprint", true},
		{"stop", true},
		{"event_source", true},
		{"decision", true},
		{"ban", true},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			if _, ok := Get(c.kind); ok != c.wantOK {
				t.Fatalf("Get(%q) ok = %v, want %v", c.kind, ok, c.wantOK)
			}
		})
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
