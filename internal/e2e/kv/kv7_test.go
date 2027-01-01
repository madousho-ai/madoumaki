//go:build integration

package kv_test

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/runner"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// waitIssued waits until n turns of the group's KV rate limit were handed out, i.e. n KV nodes
// took a turn and the later ones are waiting for it.
func waitIssued(t *testing.T, env *testutil.AppEnv, groupID int64, n int) {
	t.Helper()
	var got string
	ok := testutil.Poll(recordWait, 10*time.Millisecond, func() bool {
		got, _ = env.Valkey.HGet(context.Background(), kv.TurnKey(groupID), "issued").Result()
		return got == strconv.Itoa(n)
	})
	if !ok {
		t.Fatalf("group %d: %q turns issued, want %d", groupID, got, n)
	}
}

func stepError(t *testing.T, tr records.Trace, id string) string {
	t.Helper()
	s := step(t, tr, id)
	return s.Status + " " + mustJSON(t, s.Error)
}

// group-kvdb: when the group's KV rate limit would make a node wait longer than its max_wait the node
// fails at once as group_kv/group_kv_busy, the blueprint is listed among the busy failures and the
// Root group list counts it. A wait cut short by the task deadline is also busy, not task_timeout:
// classify must look at group KV errors before the task context (runner/errors.go).
func TestKV7_BusyIsGroupKVNotTimeout(t *testing.T) {
	t.Parallel()

	start := func(t *testing.T, tune func(*runner.Options)) (*testutil.AppEnv, testutil.ServedGroup, *testutil.Client, *gatedSleep, int64) {
		t.Helper()
		gs := newGatedSleep()
		env := testutil.StartApp(t, testutil.AppOptions{
			TuneGroupKV: func(o *groupkv.Options) { o.Clock, o.Sleep = gs.Now, gs.Sleep },
			TuneRunner: func(o *runner.Options) {
				o.Clock = gs.Now
				if tune != nil {
					tune(o)
				}
			},
		})
		t.Cleanup(func() { gs.Release(0) })
		g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{42}})
		owner := env.Login(t, g.Owner)
		setLimits(t, env, g.ID, nil, new(1), new(1), false)
		bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message,
			bp.Record(),
			bp.KVWrite("incr", "hits").Set("max_wait", 2),
		))
		return env, g, owner, gs, bp.MainID(t, env, g.ID)
	}

	t.Run("QueueFull", func(t *testing.T) {
		t.Parallel()
		env, g, owner, gs, id := start(t, nil)
		gs.Hold()
		// Rate 1/s, burst 1: the first turn is free, the second waits 1s, the third 2s (= max_wait),
		// the fourth would wait 3s.
		env.TG.PushGroupMessage(g.ChatID, text(42, "1"))
		env.WaitRecords(t, g.ID, 1, recordWait)
		env.TG.PushGroupMessage(g.ChatID, text(42, "2"))
		waitIssued(t, env, g.ID, 2)
		env.TG.PushGroupMessage(g.ChatID, text(42, "3"))
		waitIssued(t, env, g.ID, 3)
		env.TG.PushGroupMessage(g.ChatID, text(42, "4"))
		rs := env.WaitRecords(t, g.ID, 2, recordWait)

		busy := trace(t, owner, g.ID, rs[1].ID)
		if got, want := stepError(t, busy, "kvdb1"), `failed {"category":"group_kv","reason":"group_kv_busy"}`; got != want {
			t.Fatalf("fourth KV node: %s, want %s", got, want)
		}
		if busy.Outcome != records.OutcomeFailed {
			t.Fatalf("busy execution outcome %q, want failed", busy.Outcome)
		}

		// One second on the second turn is due; the third waiter then sleeps the last second itself.
		gs.Release(time.Second)
		rs = env.WaitRecords(t, g.ID, 4, recordWait)
		var values []float64
		for _, r := range []int{0, 2, 3} {
			s := step(t, trace(t, owner, g.ID, rs[r].ID), "kvdb1")
			if s.KV == nil || s.KV.Result == nil {
				t.Fatalf("record %d: no KV result: %s", rs[r].ID, mustJSON(t, s))
			}
			values = append(values, s.KV.Result.Value.(float64))
		}
		slices.Sort(values)
		if !slices.Equal(values, []float64{1, 2, 3}) {
			t.Fatalf("the three admitted increments returned %v, want [1 2 3]", values)
		}

		var fails struct {
			Items []struct {
				BlueprintID   int64  `json:"blueprint_id"`
				BlueprintName string `json:"blueprint_name"`
				NodeID        string `json:"node_id"`
				NodeName      string `json:"node_name"`
			} `json:"items"`
		}
		owner.Get(t, testutil.GroupPath(g.ID, "kv-busy-failures")).MustStatus(t, http.StatusOK).JSON(t, &fails)
		if got, want := mustJSON(t, fails.Items), `[{"blueprint_id":`+strconv.FormatInt(id, 10)+`,"blueprint_name":"主蓝图","node_id":"kvdb1","node_name":"kvdb1"}]`; got != want {
			t.Fatalf("kv-busy-failures %s, want %s", got, want)
		}

		var list struct {
			Items []struct {
				ID int64 `json:"id"`
				KV struct {
					Busy24h int64 `json:"busy_24h"`
				} `json:"kv"`
			} `json:"items"`
		}
		env.Root(t).Get(t, "/api/root/groups").MustStatus(t, http.StatusOK).JSON(t, &list)
		if len(list.Items) != 1 || list.Items[0].ID != g.ID {
			t.Fatalf("root group list %s, want only group %d", mustJSON(t, list.Items), g.ID)
		}
		if got := list.Items[0].KV.Busy24h; got != 1 {
			t.Fatalf("busy_24h = %d, want 1", got)
		}
	})

	t.Run("DeadlineWhileWaiting", func(t *testing.T) {
		t.Parallel()
		// max_wait is cut to what is left of the task, so the second node takes a 1s turn and then
		// waits until the task context ends.
		env, g, owner, gs, _ := start(t, func(o *runner.Options) { o.TaskTimeout = 1500 * time.Millisecond })
		gs.Hold()
		env.TG.PushGroupMessage(g.ChatID, text(42, "1"))
		env.WaitRecords(t, g.ID, 1, recordWait)
		env.TG.PushGroupMessage(g.ChatID, text(42, "2"))
		rs := env.WaitRecords(t, g.ID, 2, recordWait)
		tr := trace(t, owner, g.ID, rs[1].ID)
		if got, want := stepError(t, tr, "kvdb1"), `failed {"category":"group_kv","reason":"group_kv_busy"}`; got != want {
			t.Fatalf("KV node cut off by the task deadline: %s, want %s", got, want)
		}
		// Two turns issued: the second node took its turn and failed while waiting, not at Take.
		waitIssued(t, env, g.ID, 2)
	})
}
