//go:build integration

package kv_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// group-kvdb: increments that arrive together never overwrite each other. The write transaction
// starts with the counter row update (groupkv/service.go) because SQLite has no row locks; run this
// on PostgreSQL as well.
func TestKV2_ConcurrentIncrementsAreExact(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	owner := env.Login(t, g.Owner)
	setLimits(t, env, g.ID, nil, new(-1), new(-1), false)
	bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.Record(), bp.KVWrite("incr", "hits")))

	for range 20 {
		env.TG.PushGroupMessage(g.ChatID, text(42, "hi"))
	}
	rs := env.WaitRecords(t, g.ID, 20, recordWait)
	if len(rs) != 20 {
		t.Fatalf("%d records, want 20", len(rs))
	}
	got := make([]float64, len(rs))
	for i, r := range rs {
		s := step(t, trace(t, owner, g.ID, r.ID), "kvdb1")
		if s.KV == nil || s.KV.Result == nil {
			t.Fatalf("record %d: no KV result: %s", r.ID, mustJSON(t, s))
		}
		v, ok := s.KV.Result.Value.(float64)
		if !ok {
			t.Fatalf("record %d: value %#v is not a number", r.ID, s.KV.Result.Value)
		}
		got[i] = v
	}
	slices.Sort(got)
	want := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	if !slices.Equal(got, want) {
		t.Fatalf("increment results %v, want %v", got, want)
	}

	var e entry
	getEntry(t, owner, g.ID, "hits").MustStatus(t, http.StatusOK).JSON(t, &e)
	if e.Value == nil || *e.Value != "20" {
		t.Fatalf("stored hits = %v, want \"20\"", mustJSON(t, e))
	}
}
