//go:build integration

package actions

import (
	"context"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/actions"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// sleeps records the waits of Telegram 429 retries instead of sleeping them.
type sleeps struct {
	mu sync.Mutex
	d  []time.Duration
}

func (s *sleeps) tune(o *actions.Options) {
	o.Sleep = func(_ context.Context, d time.Duration) error {
		s.mu.Lock()
		s.d = append(s.d, d)
		s.mu.Unlock()
		return nil
	}
}

func (s *sleeps) got() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.d)
}

// ACT-20 (action-nodes; ef0b540: only the Telegram call is retried, §17).
func TestACT20_Telegram429Retry(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T, s *sleeps, admins ...int64) (*testutil.AppEnv, testutil.ServedGroup, *testutil.Client) {
		t.Helper()
		env := testutil.StartApp(t, testutil.AppOptions{TuneActions: s.tune})
		g := env.ServeGroup(t, testutil.GroupOptions{Admins: admins})
		return env, g, env.Login(t, g.Owner)
	}

	t.Run("429 then ok", func(t *testing.T) {
		t.Parallel()
		s := &sleeps{}
		env, g, owner := start(t, s)
		bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.Delete()))
		env.TG.FailNext("deleteMessage", g.ChatID, 1, 429, 1)
		env.TG.PushGroupText(g.ChatID, 500, "x")
		env.Settle(t)

		if n := len(env.TG.Calls("deleteMessage", g.ChatID)); n != 2 {
			t.Errorf("deleteMessage calls %d, want 2", n)
		}
		if got := s.got(); !slices.Equal(got, []time.Duration{time.Second}) {
			t.Errorf("waits %v, want [1s] from retry_after", got)
		}
		logs := actionLogs(t, owner, g.ID)
		if len(logs) != 1 || logs[0].Action != "delete_message" || logs[0].Result != "ok" {
			t.Fatalf("action logs %+v, want one delete_message/ok", logs)
		}
	})
	t.Run("429 three times", func(t *testing.T) {
		t.Parallel()
		s := &sleeps{}
		env, g, owner := start(t, s)
		bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.Delete()))
		env.TG.FailNext("deleteMessage", g.ChatID, 3, 429, 1)
		env.TG.PushGroupText(g.ChatID, 500, "x")
		env.Settle(t)

		if n := len(env.TG.Calls("deleteMessage", g.ChatID)); n != 3 {
			t.Errorf("deleteMessage calls %d, want 3", n)
		}
		if got := s.got(); !slices.Equal(got, []time.Duration{time.Second, time.Second}) {
			t.Errorf("waits %v, want [1s 1s]", got)
		}
		logs := actionLogs(t, owner, g.ID)
		if len(logs) != 1 || logs[0].Result != "failed" || deref(logs[0].Reason) != "telegram_rate_limited" {
			t.Fatalf("action logs %+v, want one failed/telegram_rate_limited", logs)
		}
	})
	t.Run("500 not retried", func(t *testing.T) {
		t.Parallel()
		s := &sleeps{}
		env, g, owner := start(t, s)
		bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.Delete()))
		env.TG.FailNext("deleteMessage", g.ChatID, 1, 500, 0)
		env.TG.PushGroupText(g.ChatID, 500, "x")
		env.Settle(t)

		if n := len(env.TG.Calls("deleteMessage", g.ChatID)); n != 1 {
			t.Errorf("deleteMessage calls %d, want 1", n)
		}
		if got := s.got(); len(got) != 0 {
			t.Errorf("waits %v, want none", got)
		}
		logs := actionLogs(t, owner, g.ID)
		if len(logs) != 1 || logs[0].Result != "failed" || deref(logs[0].Reason) != "telegram_unavailable" {
			t.Fatalf("action logs %+v, want one failed/telegram_unavailable", logs)
		}
	})
	t.Run("DM retried only to the limited admin", func(t *testing.T) {
		t.Parallel()
		s := &sleeps{}
		const a, b = int64(20), int64(21)
		env, g, owner := start(t, s, a, b)
		bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.DMAdmins("selected", "可疑", a, b)))
		env.TG.FailNext("sendMessage", b, 1, 429, 1)
		env.TG.PushGroupText(g.ChatID, 500, "x")
		env.TG.WaitFor("sendMessage", 3, waitCall)
		env.Settle(t)

		got := map[int64]int{a: len(env.TG.Calls("sendMessage", a)), b: len(env.TG.Calls("sendMessage", b))}
		if want := map[int64]int{a: 1, b: 2}; !maps.Equal(got, want) {
			t.Errorf("sendMessage calls per admin %v, want %v", got, want)
		}
		if na, nb := len(env.TG.Sent(a)), len(env.TG.Sent(b)); na != 1 || nb != 1 {
			t.Errorf("delivered DMs %d and %d, want 1 each", na, nb)
		}
		results := map[int64]string{}
		for _, l := range actionLogs(t, owner, g.ID) {
			results[l.Target.ID] = l.Result
		}
		if want := map[int64]string{a: "ok", b: "ok"}; !maps.Equal(results, want) {
			t.Errorf("log results per admin %v, want %v", results, want)
		}
	})
	t.Run("send slot taken once", func(t *testing.T) {
		t.Parallel()
		s := &sleeps{}
		env, g, owner := start(t, s)
		setSendPerMinute(t, env, 1)
		bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.SendMessage("注意", 0)))
		env.TG.FailNext("sendMessage", g.ChatID, 1, 429, 1)
		env.TG.PushGroupText(g.ChatID, 500, "x")
		env.Settle(t)

		if n := len(env.TG.Calls("sendMessage", g.ChatID)); n != 2 {
			t.Errorf("sendMessage calls %d, want 2", n)
		}
		logs := actionLogs(t, owner, g.ID)
		if len(logs) != 1 || logs[0].Result != "ok" {
			t.Fatalf("action logs %+v, want one ok: a retry must not take another send slot", logs)
		}
	})
}
