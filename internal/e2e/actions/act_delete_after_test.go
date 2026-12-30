//go:build integration

package actions

import (
	"context"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/testvalkey"
)

// ACT-10 (action-nodes; the delete of a sent message is a queued task, so it survives a worker
// restart). Needs a real Valkey.
func TestACT10_DeleteAfterSurvivesWorkerRestart(t *testing.T) {
	testvalkey.RequireRealValkey(t)
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{Configure: func(c *config.Config) { c.App.Roles = []string{"http", "bot"} }})
	first := env.StartPeer(t, "worker")
	g := env.ServeGroup(t, testutil.GroupOptions{})
	owner := env.Login(t, g.Owner)
	env.EnableBlueprint(t, owner, g.ID, "notice", bp.Chain(bp.Message, bp.SendMessage("注意", 1)))

	env.TG.PushGroupText(g.ChatID, 500, "x")
	if n := len(env.TG.WaitFor("sendMessage", 1, waitCall)); n != 1 {
		t.Fatalf("sendMessage calls %d, want 1", n)
	}
	ctx := context.Background()
	if !testutil.Poll(waitCall, 10*time.Millisecond, func() bool {
		n, err := env.Valkey.ZCard(ctx, "asynq:{delete}:scheduled").Result()
		return err == nil && n == 1
	}) {
		t.Fatal("the delete of the sent message was not scheduled")
	}
	first.Stop()
	if n := len(env.TG.Calls("deleteMessage", g.ChatID)); n != 0 {
		t.Fatalf("deleteMessage calls %d before the new worker started, want 0", n)
	}

	env.StartPeer(t, "worker")
	dels := env.TG.WaitFor("deleteMessage", 1, waitCall)
	if len(dels) != 1 {
		t.Fatalf("deleteMessage calls %d after the new worker started, want 1", len(dels))
	}
	sent := env.TG.Sent(g.ChatID)
	if len(sent) != 1 {
		t.Fatalf("sent %d messages, want 1", len(sent))
	}
	if got, want := dels[0].Params["message_id"], itoa(int64(sent[0].ID)); got != want {
		t.Errorf("deleted message %s, want the sent message %s", got, want)
	}
	env.Settle(t)
	logs := actionLogs(t, owner, g.ID)
	if len(logs) != 2 || logs[0].Action != "send_message" || deref(logs[0].DeleteAfter) != 1 ||
		logs[1].Action != "delete_sent_message" || logs[1].Result != "ok" || deref(logs[1].MessageID) != int64(sent[0].ID) {
		t.Fatalf("action logs %+v, want send_message (delete_after 1) then delete_sent_message/ok of message %d", logs, sent[0].ID)
	}
}
