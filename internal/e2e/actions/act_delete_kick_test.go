//go:build integration

package actions

import (
	"maps"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// ACT-1 (action-nodes; unbanChatMember without only_if_banned, §17).
func TestACT1_DeleteAndKick(t *testing.T) {
	t.Parallel()
	llm := fakellm.New(t)
	env := testutil.StartApp(t, testutil.AppOptions{LLM: llm})
	const spammer = int64(500)
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{spammer}})
	owner := env.Login(t, g.Owner)
	bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message,
		bp.Condition(`evt.message.text matches "t\\.me/"`).Ref("c1"),
		bp.Delete().Ref("del"),
		bp.Kick().Ref("kick"),
		bp.Record(),
	))

	env.TG.PushGroupText(g.ChatID, spammer, "hello")
	env.Settle(t)
	if got := callCounts(env.TG, g.ChatID); len(got) != 0 {
		t.Fatalf("plain message made calls %v, want none", got)
	}

	env.TG.PushGroupText(g.ChatID, spammer, "join t.me/x now")
	env.Settle(t)

	want := map[string]int{"deleteMessage": 1, "unbanChatMember": 1}
	if got := callCounts(env.TG, g.ChatID); !maps.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	del := env.TG.Calls("deleteMessage", g.ChatID)[0]
	logs := actionLogs(t, owner, g.ID)
	if len(logs) != 2 {
		t.Fatalf("action logs %+v, want 2", logs)
	}
	if del.Params["message_id"] != itoa(*logs[0].MessageID) {
		t.Errorf("deleteMessage message_id %s, action log message %d", del.Params["message_id"], *logs[0].MessageID)
	}
	if env.TG.HasMessage(g.ChatID, int(*logs[0].MessageID)) {
		t.Errorf("message %d still in the chat", *logs[0].MessageID)
	}
	unban := env.TG.Calls("unbanChatMember", g.ChatID)[0]
	if unban.Params["user_id"] != "500" {
		t.Errorf("unbanChatMember user_id %q, want 500", unban.Params["user_id"])
	}
	if v, ok := unban.Params["only_if_banned"]; ok {
		t.Errorf("unbanChatMember carries only_if_banned=%q; a member still in the chat would not be removed", v)
	}
	if logs[0].Action != "delete_message" || logs[0].Result != "ok" || logs[1].Action != "kick" || logs[1].Result != "ok" {
		t.Errorf("action logs %s/%s, %s/%s; want delete_message/ok, kick/ok", logs[0].Action, logs[0].Result, logs[1].Action, logs[1].Result)
	}
	if n := len(llm.Requests()); n != 0 {
		t.Errorf("LLM upstream got %d requests, want 0", n)
	}
	if got := memberStatus(t, env.TG, g.ChatID, spammer); got != "left" {
		t.Fatalf("kicked member status %q, want left", got)
	}
	env.TG.JoinMember(g.ChatID, spammer, faketg.JoinOptions{})
	if got := memberStatus(t, env.TG, g.ChatID, spammer); got != string(models.ChatMemberTypeMember) {
		t.Errorf("kicked member could not rejoin: status %q", got)
	}
}
