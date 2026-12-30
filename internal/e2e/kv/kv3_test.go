//go:build integration

package kv_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// group-kvdb: a dry run computes KV writes against the real store through an overlay (0bc9531) and
// never writes the store itself.
func TestKV3_DryRunDoesNotWrite(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	owner := env.Login(t, g.Owner)
	id := env.EnableBlueprint(t, owner, g.ID, "warn", bp.Chain(bp.Message, bp.Record()))
	env.TG.PushGroupMessage(g.ChatID, text(42, "spam"))
	rs := env.WaitRecords(t, g.ID, 1, recordWait)
	setString(t, owner, g.ID, "warn:42", "2")

	graph := bp.Chain(bp.Message,
		bp.KVWrite("incr", "warn:{{ src.sender.id }}"),
		bp.Condition("kvdb1.value >= 3").Else(bp.AddLabels("under")),
		bp.AddLabels("over"),
	)
	var out struct {
		Trace records.Trace `json:"trace"`
	}
	owner.Post(t, testutil.GroupPath(g.ID, "blueprints", strconv.FormatInt(id, 10), "dry-run"),
		map[string]any{"graph": graph, "sample": map[string]any{"record_id": rs[0].ID}}).MustStatus(t, http.StatusOK).JSON(t, &out)

	kvs := step(t, out.Trace, "kvdb1")
	if kvs.KV == nil || !kvs.KV.DryRun {
		t.Fatalf("kv step is not marked dry_run: %s", mustJSON(t, kvs))
	}
	if got, want := kvResult(t, out.Trace, "kvdb1"), `{"value":3,"full":false}`; got != want {
		t.Fatalf("dry-run kv result %s, want %s", got, want)
	}
	if got, want := mustJSON(t, kvs.KV.Args), `{"amount":"1","key":"warn:42"}`; got != want {
		t.Fatalf("dry-run kv args %s, want %s", got, want)
	}
	cs := step(t, out.Trace, "c1")
	if cs.Port == nil || *cs.Port != "yes" {
		t.Fatalf("condition took port %v, want yes: %s", cs.Port, mustJSON(t, cs))
	}
	if got, want := mustJSON(t, out.Trace.Labels), `["over"]`; got != want {
		t.Fatalf("dry-run labels %s, want %s", got, want)
	}

	var e entry
	getEntry(t, owner, g.ID, "warn:42").MustStatus(t, http.StatusOK).JSON(t, &e)
	if e.Value == nil || *e.Value != "2" {
		t.Fatalf("warn:42 after the dry run = %s, want value \"2\"", mustJSON(t, e))
	}
}
