//go:build integration

package servicebot

import (
	"context"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

func pendingTasks(t *testing.T, env *testutil.AppEnv, queue string) int64 {
	t.Helper()
	n, err := env.Valkey.LLen(context.Background(), "asynq:{"+queue+"}:pending").Result()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func scheduledTasks(t *testing.T, env *testutil.AppEnv, queue string) int64 {
	t.Helper()
	n, err := env.Valkey.ZCard(context.Background(), "asynq:{"+queue+"}:scheduled").Result()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// SVC-6: after X→Y→X, a task and a delayed delete made under the old binding do nothing; new
// events run normally. Needs real time: the delete is an asynq scheduled task (1 s).
func TestSVC6_RebindVoidsOldTasks(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{
		Configure: func(c *config.Config) { c.App.Roles = []string{"http", "bot"} },
	})
	worker := env.StartPeer(t, "worker")
	s := serveWithUserBot(t, env, 7006, testutil.GroupOptions{Members: []int64{500}})
	g, x := s.G, s.X
	y := newUserBot(env, 7016)
	register(t, env, g.Owner, y)
	joinGroup(t, env, y, g.ChatID, g.Owner)
	waitGrant(t, env, y.ID, g.ID, true)

	// The two blueprints, one per text, are the two branches of one condition.
	bp.CommitMain(t, env, g.ID, s.Owner.TelegramID, bp.Chain(bp.Message,
		bp.Condition(`evt.message.text == "a"`).Else(bp.Record().Ref("rec")), bp.SendMessage("tmp", 1), bp.Record().Ref("send")))

	env.TG.PushGroupText(g.ChatID, 500, "a")
	env.WaitRecords(t, g.ID, 1, wait)
	sent := env.TG.SentBy(x.Token, g.ChatID)
	if len(sent) != 1 || sent[0].Text != "tmp" {
		t.Fatalf("X sent %+v, want one tmp", sent)
	}
	if n := scheduledTasks(t, env, "delete"); n != 1 {
		t.Fatalf("scheduled deletes = %d, want 1", n)
	}
	worker.Stop()

	env.TG.PushGroupText(g.ChatID, 500, "b")
	if !testutil.Poll(wait, 5*e2eTick, func() bool { return pendingTasks(t, env, "default") == 1 }) {
		t.Fatalf("the event for b was not queued")
	}
	chooseUser(t, s.Owner, g.ID, y)
	chooseUser(t, s.Owner, g.ID, x)
	env.StartPeer(t, "worker")

	// The old delete fires one second after it was scheduled; wait it out before the new event.
	if !testutil.Poll(wait, 10*e2eTick, func() bool {
		return scheduledTasks(t, env, "delete") == 0 && pendingTasks(t, env, "delete") == 0 && pendingTasks(t, env, "default") == 0
	}) {
		t.Fatal("queues did not drain")
	}
	env.TG.PushGroupText(g.ChatID, 500, "c")
	env.WaitRecords(t, g.ID, 2, wait)
	env.Settle(t)

	rs := recordsOf(t, env, g.ID)
	if len(rs) != 2 || i64(rs[0].BotID) != x.ID || i64(rs[1].BotID) != x.ID || recordedAt(t, rs[0]) != "main/send" || recordedAt(t, rs[1]) != "main/rec" {
		t.Fatalf("records %s, want send (a) and rec (c) by X", brief(rs))
	}
	if n := len(env.TG.CallsFor(x.Token, "deleteMessage")); n != 0 {
		t.Fatalf("deleteMessage with X = %d, want 0", n)
	}
	if !env.TG.HasMessage(g.ChatID, sent[0].ID) {
		t.Fatal("the message sent under the old binding was deleted")
	}
}
