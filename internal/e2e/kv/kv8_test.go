//go:build integration

package kv_test

import (
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// group-kvdb / runner_arch: an execution waiting for a group KV turn gives up its execution slot, so
// with one worker another group's message still runs while group A waits.
func TestKV8_WaitingForATurnFreesTheSlot(t *testing.T) {
	t.Parallel()
	gs := newGatedSleep()
	env := testutil.StartApp(t, testutil.AppOptions{
		Configure:   func(c *config.Config) { c.Worker.Concurrency = 1 },
		TuneGroupKV: func(o *groupkv.Options) { o.Clock, o.Sleep = gs.Now, gs.Sleep },
		TuneRunner:  func(o *runner.Options) { o.Clock = gs.Now },
	})
	t.Cleanup(func() { gs.Release(0) })
	a := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	b := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
	owner := env.Login(t, a.Owner)
	setLimits(t, env, a.ID, nil, new(1), new(1), false)
	graph := bp.Chain(bp.Message, bp.Record(), bp.KVWrite("incr", "hits").Set("max_wait", 2))
	bp.CommitMain(t, env, a.ID, owner.TelegramID, graph)
	bp.CommitMain(t, env, b.ID, owner.TelegramID, graph)

	gs.Hold()
	env.TG.PushGroupMessage(a.ChatID, text(42, "1"))
	env.WaitRecords(t, a.ID, 1, recordWait)
	env.TG.PushGroupMessage(a.ChatID, text(42, "2"))
	waitIssued(t, env, a.ID, 2)

	env.TG.PushGroupMessage(b.ChatID, text(42, "b"))
	rb := env.WaitRecords(t, b.ID, 1, recordWait)
	if got, want := kvResult(t, trace(t, owner, b.ID, rb[0].ID), "kvdb1"), `{"value":1,"full":false}`; got != want {
		t.Fatalf("group B while A waits: %s, want %s", got, want)
	}
	var n int64
	if err := env.DB.Table("execution_records").Where("group_id = ?", a.ID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("group A has %d records while its second message waits, want 1", n)
	}

	gs.Release(time.Second)
	ra := env.WaitRecords(t, a.ID, 2, recordWait)
	if got, want := kvResult(t, trace(t, owner, a.ID, ra[1].ID), "kvdb1"), `{"value":2,"full":false}`; got != want {
		t.Fatalf("group A after its turn: %s, want %s", got, want)
	}
}
