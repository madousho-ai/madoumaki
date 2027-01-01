//go:build integration

package runner_test

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// RUN-1 停着的执行不挡别人：执行位只有 1 个，A 群在等 KV 名额时 B 群照常执行完，A 随后也完成。
func TestRUN1_ParkedExecutionDoesNotBlockOthers(t *testing.T) {
	t.Parallel()
	g := newGate()
	env := newApp(t, testutil.AppOptions{
		Configure:   func(c *config.Config) { c.Worker.Concurrency = 1 },
		TuneGroupKV: func(o *groupkv.Options) { o.Sleep = g.sleep },
	})
	t.Cleanup(g.release)
	a := env.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	b := env.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	owner := env.Login(t, ownerID)
	limitKV(t, env, a.ID)
	bp.CommitMain(t, env, a.ID, ownerID, bp.Chain(bp.Message, warnChain(), bp.Record()))
	bp.CommitMain(t, env, b.ID, ownerID, bp.Chain(bp.Message, bp.Record()))

	say(env, a.ChatID, 41, "uses the only token")
	env.WaitRecords(t, a.ID, 1, waitFor)
	say(env, a.ChatID, 42, "must wait")
	g.waitEntered(t, 1)

	say(env, b.ChatID, 41, "no KV")
	recB := env.WaitRecords(t, b.ID, 1, waitFor)[0]
	if n := recordCount(t, env, a.ID); n != 1 {
		t.Fatalf("group A has %d records while its second execution waits, want 1", n)
	}

	g.release()
	rs := env.WaitRecords(t, a.ID, 2, waitFor)
	if rs[1].ID <= recB.ID {
		t.Fatalf("A's waiting execution recorded as %d, before B's %d", rs[1].ID, recB.ID)
	}
	d := record(t, owner, a.ID, rs[1].ID)
	if s := kvStep(t, d); s.Status != records.StatusOK || senderOf(d) != 42 {
		t.Fatalf("waiting execution: KV step %+v sender %d, want ok for 42", s, senderOf(d))
	}
	if v := kvValue(t, owner, a.ID, "warn:42"); v != "1" {
		t.Fatalf("warn:42 = %q, want 1", v)
	}
}

// RUN-2 排队满就立刻失败：每群最多 2 个在等，第 3 个立即以 group_kv/group_kv_busy 失败，前 2 个照常完成。
func TestRUN2_FullWaitLineFailsAtOnce(t *testing.T) {
	t.Parallel()
	g := newGate()
	env := newApp(t, testutil.AppOptions{
		Configure:   func(c *config.Config) { c.Worker.Concurrency = 1 },
		TuneGroupKV: func(o *groupkv.Options) { o.Sleep = g.sleep },
		TuneRunner:  func(o *runner.Options) { o.KVWaitPerGroup = 2 },
	})
	t.Cleanup(g.release)
	a := env.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	owner := env.Login(t, ownerID)
	limitKV(t, env, a.ID)
	bp.CommitMain(t, env, a.ID, ownerID, bp.Chain(bp.Message, warnChain(), bp.Record()))
	id := bp.MainID(t, env, a.ID)

	say(env, a.ChatID, 41, "uses the only token")
	env.WaitRecords(t, a.ID, 1, waitFor)
	for _, from := range []int64{42, 43, 44} {
		say(env, a.ChatID, from, "waits")
	}
	g.waitEntered(t, 2)
	failed := waitTraces(t, owner, a.ID, id, 1).Items[0]
	want := &records.StepError{Category: runner.CategoryGroupKV, Reason: groupkv.ReasonBusy}
	if !reflect.DeepEqual(failed.Error, want) || failed.Outcome != records.OutcomeFailed {
		t.Fatalf("third waiter's trace %+v error %+v, want failed with %+v", failed, failed.Error, want)
	}
	if n := recordCount(t, env, a.ID); n != 1 {
		t.Fatalf("%d records while two executions wait, want 1", n)
	}

	g.release()
	rs := env.WaitRecords(t, a.ID, 3, waitFor)
	env.Settle(t)
	var senders []int64
	for _, r := range rs {
		senders = append(senders, senderOf(record(t, owner, a.ID, r.ID)))
	}
	slices.Sort(senders)
	if n := recordCount(t, env, a.ID); n != 3 || len(senders) != 3 || senders[0] != 41 || slices.Contains(senders[1:], 41) {
		t.Fatalf("records %d from senders %v, want 3: 41 and two of 42-44", n, senders)
	}
	if p := waitTraces(t, owner, a.ID, id, 1); p.Total != 1 {
		t.Fatalf("%d failed traces after the waiters finished, want 1", p.Total)
	}
}

// RUN-3 正常关机不丢任务：执行停在 KV 等待上时停掉 worker，关机等它跑完，正好留下一条执行记录。
func TestRUN3_ShutdownWaitsForParkedExecution(t *testing.T) {
	t.Parallel()
	g := newGate()
	env := newApp(t, testutil.AppOptions{
		Configure:   func(c *config.Config) { c.App.Roles = []string{"http", "bot"} },
		TuneGroupKV: func(o *groupkv.Options) { o.Sleep = g.sleep },
	})
	t.Cleanup(g.release)
	a := env.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	owner := env.Login(t, ownerID)
	limitKV(t, env, a.ID)
	bp.CommitMain(t, env, a.ID, ownerID, bp.Chain(bp.Message, warnChain(), bp.Record()))
	w := env.StartPeer(t, "worker")

	say(env, a.ChatID, 41, "uses the only token")
	env.WaitRecords(t, a.ID, 1, waitFor)
	say(env, a.ChatID, 42, "waits through shutdown")
	g.waitEntered(t, 1)

	stopped := make(chan struct{})
	go func() { w.Stop(); close(stopped) }()
	// asynq takes the worker out of asynq:servers early in its shutdown, before the runner drains.
	if !testutil.Poll(waitFor, 10*time.Millisecond, func() bool {
		n, err := env.Valkey.ZCard(context.Background(), "asynq:servers").Result()
		return err == nil && n == 0
	}) {
		t.Fatal("the worker never began shutting down")
	}
	select {
	case <-stopped:
		t.Fatal("the worker stopped while an execution was still waiting for the group KV store")
	default:
	}
	g.release()
	select {
	case <-stopped:
	case <-time.After(waitFor):
		t.Fatal("the worker did not stop after the waiting execution was let through")
	}

	if n := recordCount(t, env, a.ID); n != 2 {
		t.Fatalf("%d records after shutdown, want 2", n)
	}
	if v := kvValue(t, owner, a.ID, "warn:42"); v != "1" {
		t.Fatalf("warn:42 = %q, want 1", v)
	}
	env.WaitIdle(t)
	if n := recordCount(t, env, a.ID); n != 2 {
		t.Fatalf("%d records once the queues are idle, want 2 (no second run)", n)
	}
}
