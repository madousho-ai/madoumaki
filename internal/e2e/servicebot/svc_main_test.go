//go:build integration

package servicebot

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// SVC-1: register → choose → execute; every action goes out with the user bot's token.
func TestSVC1_RegisterChooseExecute(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	s := serveWithUserBot(t, env, 7001, testutil.GroupOptions{Members: []int64{500}})
	g, x := s.G, s.X
	mainBefore := len(mainCallsIn(env, g.ChatID, actionMethods...))

	bp.CommitMain(t, env, g.ID, s.Owner.TelegramID, bp.Chain(bp.Message, bp.Delete(), bp.SendMessage("已处理", 0), bp.Record()))
	env.TG.PushGroupText(g.ChatID, 500, "spam")

	rs := env.WaitRecords(t, g.ID, 1, wait)
	env.WaitIdle(t)
	if len(rs) != 1 {
		t.Fatalf("records = %d, want 1", len(rs))
	}
	if i64(rs[0].BotID) != x.ID || i64(rs[0].BotOwnerTgID) != g.Owner {
		t.Fatalf("record bot_id=%d owner=%d, want %d/%d", i64(rs[0].BotID), i64(rs[0].BotOwnerTgID), x.ID, g.Owner)
	}
	if n := len(env.TG.CallsFor(x.Token, "deleteMessage", g.ChatID)); n != 1 {
		t.Fatalf("deleteMessage with X's token = %d, want 1", n)
	}
	sent := env.TG.SentBy(x.Token, g.ChatID)
	if len(sent) != 1 || sent[0].Text != "已处理" {
		t.Fatalf("X sent %+v, want one message 已处理", sent)
	}
	if n := len(mainCallsIn(env, g.ChatID, actionMethods...)) - mainBefore; n != 0 {
		t.Fatalf("main bot made %d action calls in the group, want 0: %+v", n, mainCallsIn(env, g.ChatID, actionMethods...))
	}
	logs := actionLogs(t, env, g.ID)
	if len(logs) != 2 {
		t.Fatalf("action logs = %+v, want 2", logs)
	}
	for _, l := range logs {
		if l.Result != "ok" || i64(l.BotID) != x.ID || i64(l.BotOwnerTgID) != g.Owner {
			t.Fatalf("action log %s result=%s bot=%d owner=%d, want ok/%d/%d", l.Action, l.Result, i64(l.BotID), i64(l.BotOwnerTgID), x.ID, g.Owner)
		}
	}
	if logs[0].Action != "delete_message" || logs[1].Action != "send_message" {
		t.Fatalf("action log actions %s, %s; want delete_message, send_message", logs[0].Action, logs[1].Action)
	}
}

// SVC-2: an event both the main bot and X receive becomes one task, run by X.
func TestSVC2_OneTaskPerEvent(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	s := serveWithUserBot(t, env, 7002, testutil.GroupOptions{Members: []int64{500}})
	g, x := s.G, s.X

	// One main blueprint with a line per event, where there were three blueprints; edited messages
	// always reach the message line (the edits switch is gone).
	c := bp.CommitMain(t, env, g.ID, s.Owner.TelegramID, bp.Main(
		bp.On(bp.Message, bp.Record().Ref("rmsg")),
		bp.On(bp.MemberJoin, bp.Record().Ref("rjoin")),
		bp.On(bp.JoinRequest, bp.Record().Ref("rreq")),
	)).Commit

	env.TG.PushGroupMessage(g.ChatID, models.Message{ID: 90001, From: &models.User{ID: 500, FirstName: "m"}, Text: "hello"})
	env.WaitRecords(t, g.ID, 1, wait)
	env.TG.PushGroupEdit(g.ChatID, models.Message{ID: 90001, From: &models.User{ID: 500, FirstName: "m"}, Text: "hello again"}, int(time.Now().Unix()))
	env.WaitRecords(t, g.ID, 2, wait)
	env.TG.JoinMember(g.ChatID, 600, faketg.JoinOptions{})
	env.WaitRecords(t, g.ID, 3, wait)
	env.TG.PushJoinRequest(g.ChatID, models.User{ID: 700, FirstName: "r"}, "", nil, 0)
	env.WaitRecords(t, g.ID, 4, wait)
	env.Settle(t)

	type key struct {
		commit   int64
		recorded string
		event    string
		edited   bool
	}
	got := map[key]int{}
	for _, r := range recordsOf(t, env, g.ID) {
		if i64(r.BotID) != x.ID {
			t.Fatalf("record %d (%s) bot_id=%d, want %d", r.ID, r.Event, i64(r.BotID), x.ID)
		}
		got[key{r.CommitID, recordedAt(t, r), r.Event, r.Edited}]++
	}
	want := map[key]int{
		{c, "main/rmsg", bp.Message, false}:     1,
		{c, "main/rmsg", bp.Message, true}:      1,
		{c, "main/rjoin", bp.MemberJoin, false}: 1,
		{c, "main/rreq", bp.JoinRequest, false}: 1,
	}
	if !maps.Equal(got, want) {
		t.Fatalf("records by commit/record node/event/edited = %v, want %v", got, want)
	}

	// chat_member and chat_join_request only arrive when listed explicitly (bot/bot.go AllowedUpdates).
	calls := env.TG.CallsFor(x.Token, "getUpdates")
	if len(calls) == 0 {
		t.Fatal("X never polled")
	}
	wantAllowed := `["message","edited_message","my_chat_member","chat_member","chat_join_request"]`
	if a := calls[len(calls)-1].Params["allowed_updates"]; a != wantAllowed {
		t.Fatalf("X allowed_updates = %s, want %s", a, wantAllowed)
	}
	wantMain := []string{"message", "edited_message", "callback_query", "my_chat_member", "chat_member", "chat_join_request"}
	if a := env.TG.AllowedUpdates(); !slices.Equal(a, wantMain) {
		t.Fatalf("main allowed_updates = %v, want %v", a, wantMain)
	}
}
