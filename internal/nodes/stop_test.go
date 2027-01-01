package nodes

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestStopParseConfig(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, ` { } `} {
		t.Run(raw+" is accepted", func(t *testing.T) {
			if got := parseCfg(t, "stop", raw); !reflect.DeepEqual(got, &StopConfig{}) {
				t.Fatalf("config = %#v, want &StopConfig{}", got)
			}
		})
	}
	runParseErrCases(t, "stop", []parseCase{
		{"any field is an unknown value", `{"folder":"f1"}`, []gotErr{{Path: "folder", Code: "unknown_value"}}},
		{"every field is reported, sorted", `{"z":1,"a":null}`, []gotErr{{Path: "a", Code: "unknown_value"}, {Path: "z", Code: "unknown_value"}}},
		{"a config that is not an object", `[]`, []gotErr{{Path: "", Code: "not_object"}}},
		{"a string config is not an object", `"stop"`, []gotErr{{Path: "", Code: "not_object"}}},
	})
}

func TestStopMarshalJSON(t *testing.T) {
	got, err := parseCfg(t, "stop", `null`).(json.Marshaler).MarshalJSON()
	if err != nil || string(got) != `{}` {
		t.Fatalf("MarshalJSON = %s, %v; want {}, nil", got, err)
	}
}

func TestStopKind(t *testing.T) {
	k, _ := Get("stop")
	c := parseCfg(t, "stop", `{}`)
	if got, want := k.Ports(c), []Port{{Name: "in", Kind: "exec_in", Required: true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Ports = %+v, want %+v (no execution output)", got, want)
	}
	if got := k.RefPrefix(); got != "s" {
		t.Fatalf("RefPrefix = %q, want s", got)
	}
	if info, _ := Info("stop"); info.Placement != "sub" || info.Macro {
		t.Fatalf("Info(stop) = %+v, want placement sub, not a macro", info)
	}
	if got := flat(Bind("stop", c, subCtx("message"), nil)); !reflect.DeepEqual(got, []gotErr{}) {
		t.Fatalf("Bind = %+v, want none", got)
	}
	// research R8: reaching a stop node ends the whole execution normally.
	res, err := k.Run(t.Context(), nil, c, nil)
	if err != nil || !reflect.DeepEqual(res, Result{Stop: true}) {
		t.Fatalf("Run = %+v, %v; want {Stop: true}, nil", res, err)
	}
}
