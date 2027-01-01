//go:build integration

package servicebot

import (
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

func leaderHeld(t *testing.T, env *testutil.AppEnv) bool {
	t.Helper()
	n, err := env.Valkey.Exists(ctx(), kv.BotLeaderKey).Result()
	if err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// SVC-9: two bot processes hand the lease over without losing, doubling or double-polling updates.
// Group A is served by the main bot (it also gets the duplicated update), group B by user bot X.
func TestSVC9_BotProcessHandover(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{
		Configure: func(c *config.Config) { c.App.Roles = []string{"http", "worker"} },
	})
	first := env.StartPeer(t, "bot")
	if !testutil.Poll(wait, 5*e2eTick, func() bool { return leaderHeld(t, env) }) {
		t.Fatal("the first bot process never took the lease")
	}
	env.StartPeer(t, "bot")

	a := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{500}})
	s := serveWithUserBot(t, env, 7009, testutil.GroupOptions{Members: []int64{500}})
	b, x := s.G, s.X
	ownerA := env.Login(t, a.Owner)
	bp.CommitMain(t, env, a.ID, ownerA.TelegramID, bp.Chain(bp.Message, bp.Record()))
	bp.CommitMain(t, env, b.ID, s.Owner.TelegramID, bp.Chain(bp.Message, bp.Record()))

	push := func(n int) {
		for range n {
			env.TG.PushGroupText(a.ChatID, 500, "a")
			env.TG.PushGroupText(b.ChatID, 500, "b")
		}
	}
	push(5)
	env.WaitRecords(t, a.ID, 5, wait)
	env.WaitRecords(t, b.ID, 5, wait)

	stopped := make(chan struct{})
	push(2)
	go func() { first.Stop(); close(stopped) }()
	push(3)
	<-stopped
	// The standby retries the lease every 5 s; a bots-changed message wakes it now.
	if err := env.Valkey.Publish(ctx(), kv.BotsChangedChannel, "").Err(); err != nil {
		t.Fatal(err)
	}
	env.WaitRecords(t, a.ID, 10, wait)
	env.WaitRecords(t, b.ID, 10, wait)

	fg, _ := env.TG.Group(a.ChatID)
	env.TG.PushUpdateTwice(models.Update{Message: &models.Message{ID: 95001, Date: int(time.Now().Unix()),
		Chat: models.Chat{ID: a.ChatID, Type: models.ChatTypeSupergroup, Title: fg.Title},
		From: &models.User{ID: 500, FirstName: "m"}, Text: "dup"}})
	env.WaitRecords(t, a.ID, 11, wait)
	env.Settle(t)

	if n := len(recordsOf(t, env, a.ID)); n != 11 {
		t.Fatalf("group A records = %d, want 11", n)
	}
	if n := len(recordsOf(t, env, b.ID)); n != 10 {
		t.Fatalf("group B records = %d, want 10", n)
	}
	if n := env.TG.MaxActivePolls(faketg.Token); n != 1 {
		t.Fatalf("main bot MaxActivePolls = %d, want 1", n)
	}
	if n := env.TG.MaxActivePolls(x.Token); n != 1 {
		t.Fatalf("X MaxActivePolls = %d, want 1", n)
	}
}
