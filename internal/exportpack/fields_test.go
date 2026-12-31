package exportpack

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/records"
)

var (
	timeType = reflect.TypeFor[time.Time]()
	rawType  = reflect.TypeFor[json.RawMessage]()
)

func fieldKey(t reflect.Type, f reflect.StructField) (string, bool) {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "-" || !f.IsExported() {
		return "", false
	}
	if name == "" {
		name = f.Name
	}
	pkg := t.PkgPath()
	pkg = pkg[strings.LastIndex(pkg, "/")+1:]
	return pkg + "." + t.Name() + "." + name, true
}

func walkFields(root reflect.Type) map[string]bool {
	seen := map[reflect.Type]bool{}
	keys := map[string]bool{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
			if t == rawType {
				return
			}
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || t == timeType || seen[t] {
			return
		}
		seen[t] = true
		for sf := range t.Fields() {
			if k, ok := fieldKey(t, sf); ok {
				keys[k] = true
				walk(sf.Type)
			}
		}
	}
	walk(root)
	return keys
}

func unregistered(root reflect.Type) []string {
	var out []string
	for k := range walkFields(root) {
		if _, ok := fieldTable[k]; !ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

func TestFieldTableCoversTrace(t *testing.T) {
	if missing := unregistered(reflect.TypeFor[records.Trace]()); len(missing) > 0 {
		t.Fatalf("fields not in fieldTable: %v", missing)
	}
	walked := walkFields(reflect.TypeFor[records.Trace]())
	var extra []string
	for k := range fieldTable {
		if !walked[k] {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		slices.Sort(extra)
		t.Fatalf("fieldTable has fields records.Trace no longer has: %v", extra)
	}
	for _, k := range []string{"material.Snapshot.chat", "material.Message.reply", "material.File.file_unique_id",
		"records.Step.call", "records.Call.end", "records.Call.frame", "records.Frame.blueprint", "records.Frame.inputs", "records.Frame.steps",
		"records.FrameBlueprint.name", "records.StepInput.ref", "records.StepInput.const", "records.StepInput.got",
		"records.InputGot.snapshot", "records.InputGot.value", "records.RecordedAt.blueprint", "records.RecordedAt.node",
		"records.Trace.bot", "records.TraceBot.id", "records.TraceBot.owner_tg_id"} {
		if !walked[k] {
			t.Fatalf("walk did not reach %s", k)
		}
	}
}

type traceWithExtra struct {
	Trace  records.Trace `json:"trace"`
	Secret string        `json:"secret"`
}

func TestFieldTableRejectsUnregistered(t *testing.T) {
	missing := unregistered(reflect.TypeFor[traceWithExtra]())
	if want := []string{"exportpack.traceWithExtra.secret", "exportpack.traceWithExtra.trace"}; !slices.Equal(missing, want) {
		t.Fatalf("unregistered = %v, want %v", missing, want)
	}
}

func TestFieldTableValues(t *testing.T) {
	for k, h := range fieldTable {
		if !slices.Contains(handlings, h) {
			t.Errorf("%s: unknown handling %q", k, h)
		}
	}
}
