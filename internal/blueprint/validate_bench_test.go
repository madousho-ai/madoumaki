package blueprint

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/nodes"
)

// T156: how long ValidateSet takes on a set at the size limits, with many decision nodes whose answers
// later conditions read (SC-003: problems marked within a second of the last edit, 800 ms of it debounce).
// The main blueprint has 50 nodes (the three sources, a quick condition, 15 rounds of decision → condition
// → call or labels, a record node); each of the 10 sub blueprints 49 (start, 16 rounds of decision →
// condition → labels). Every decision asks three questions. No LLM upstream checker: that lookup is the
// service's, outside ValidateSet.

func benchDecision(id, event string) GraphNode {
	qs := []any{}
	for q := range 3 {
		qs = append(qs, map[string]any{"name": "q" + strconv.Itoa(q), "type": "yes_no", "instructions": "第 " + strconv.Itoa(q) + " 个问题", "options": []any{}})
	}
	cfg, err := json.Marshal(map[string]any{
		"llm_upstream": map[string]any{"kind": nodes.UpstreamPlatform, "id": 7},
		"model":        map[string]any{"preset_id": 8},
		"questions":    qs,
		"blocks":       nodes.DefaultBlocks(event),
	})
	if err != nil {
		panic(err)
	}
	return GraphNode{ID: id, Kind: nodes.KindDecision, Name: id, Ref: id, Config: cfg,
		Inputs: map[string]nodes.Input{"material": {Ref: "evt." + event}}}
}

// benchCondition reads three answers of decision i and one of the decision before it.
func benchCondition(id string, i int) GraphNode {
	prev := max(i-1, 1)
	return condNode(id, fmt.Sprintf("d%d.q0.prob > 0.5 && d%d.q1.prob < 0.9 && d%d.q2.prob > 0.1 && d%d.q0.prob > 0.2", i, i, i, prev))
}

func benchMain(subs int) Graph {
	ns := []GraphNode{quickNode("q1", allQuick)}
	es := []Edge{edge("message", "out", "q1")}
	prev, port := "q1", "yes"
	for i := 1; i <= 15; i++ {
		d, c, x := "d"+strconv.Itoa(i), "c"+strconv.Itoa(i), "x"+strconv.Itoa(i)
		var xn GraphNode
		if i <= subs {
			xn = callNode(x, benchSubKey(i), nil)
		} else {
			xn = labels(x)
		}
		ns = append(ns, benchDecision(d, "message"), benchCondition(c, i), xn)
		es = append(es, edge(prev, port, d), edge(d, "out", c), edge(c, "yes", x))
		prev, port = x, "out"
	}
	ns = append(ns, record("r1"))
	es = append(es, edge(prev, port, "r1"))
	return mainGraph(ns, es...)
}

func benchSubKey(i int) string { return fmt.Sprintf("ksub%03d", i) }

func benchSub() Graph {
	var ns []GraphNode
	es := []Edge{}
	prev, port := "st", "out"
	for i := 1; i <= 16; i++ {
		d, c, l := "d"+strconv.Itoa(i), "c"+strconv.Itoa(i), "l"+strconv.Itoa(i)
		ns = append(ns, benchDecision(d, "message"), benchCondition(c, i), labels(l))
		es = append(es, edge(prev, port, d), edge(d, "out", c), edge(c, "yes", l))
		prev, port = l, "out"
	}
	return subGraphOf("message", "[]", ns, es...)
}

// benchSet is the full-size set; unchanged keeps every sub blueprint but the first as unchanged, as a
// workspace that edited one of them is checked.
func benchSet(unchanged bool) Set {
	s := mainSet(benchMain(10))
	for i := 1; i <= 10; i++ {
		s = withSub(s, benchSubKey(i), benchSub())
		if unchanged && i > 1 {
			s = asUnchanged(s, benchSubKey(i), int64(i))
		}
	}
	return s
}

func benchmarkValidateSet(b *testing.B, unchanged bool) {
	s := benchSet(unchanged)
	if n := len(s.Blueprints["main"].Graph.Nodes); n != 50 {
		b.Fatalf("main blueprint has %d nodes, want 50", n)
	}
	if n := len(s.Blueprints[benchSubKey(1)].Graph.Nodes); n != 49 {
		b.Fatalf("sub blueprint has %d nodes, want 49", n)
	}
	res := ValidateSet(context.Background(), s, ValidateOptions{SubLimit: 10})
	if res.HasErrors() || res.Err != nil {
		b.Fatalf("the set does not pass the check: %+v", res)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ValidateSet(context.Background(), s, ValidateOptions{SubLimit: 10})
	}
}

// Every blueprint changed: all 11 graphs are checked in full (the worst case, e.g. after an import).
func BenchmarkValidateSetAllChanged(b *testing.B) { benchmarkValidateSet(b, false) }

// The main blueprint and one sub blueprint changed: the other nine only give their signature.
func BenchmarkValidateSetOneSubChanged(b *testing.B) { benchmarkValidateSet(b, true) }
