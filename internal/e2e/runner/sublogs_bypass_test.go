//go:build integration

package runner_test

import (
	"net/http"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// contracts/execution.md §5: a sub blueprint in debug mode gets a log only for an execution that entered it.
// A bypassed call does not enter its sub blueprint, so that one gets none, while the other called one does.
func TestDebugOnABypassedSubBlueprintWritesNothing(t *testing.T) {
	t.Parallel()
	f := startRecords(t, nil)
	a := bp.Sub("a", bp.Message).Name("甲").Chain(bp.AddLabels("in_a"))
	b := bp.Sub("b", bp.Message).Name("乙").Chain(bp.AddLabels("in_b"))
	c := f.commit(t, bp.Chain(bp.Message, bp.Call("a"), bp.Call("b"), bp.Record()), a, b)
	f.setDebug(t, c.Blueprints["a"])
	f.setDebug(t, c.Blueprints["b"])
	f.owner.Put(t, testutil.GroupPath(f.g.ID, "main-blueprint", "nodes", "call2", "bypass"), map[string]bool{"bypass": true}).
		MustStatus(t, http.StatusOK)

	f.post("甲")
	rec := f.recordN(t, 1)
	waitTraces(t, f.owner, f.g.ID, c.Blueprints["a"], 1)
	f.Settle(t)
	testutil.Eq(t, "labels", rec.Labels, []string{"in_a"})
	testutil.Eq(t, "logs of the called sub blueprint", f.logs(t, c.Blueprints["a"]).Total, 1)
	testutil.Eq(t, "logs of the bypassed sub blueprint", f.logs(t, c.Blueprints["b"]).Total, 0)
}
