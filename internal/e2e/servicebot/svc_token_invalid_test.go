//go:build integration

package servicebot

import (
	"testing"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

func zhNotices(c *config.Config) { c.Groups.DefaultLocale = "zh-CN" }

func tokenState(t *testing.T, env *testutil.AppEnv, botID int64) string {
	t.Helper()
	var b store.UserBot
	if err := env.DB.Where("bot_id = ?", botID).Take(&b).Error; err != nil {
		t.Fatal(err)
	}
	return b.TokenState
}

func waitTokenState(t *testing.T, env *testutil.AppEnv, botID int64, want string) {
	t.Helper()
	if !testutil.Poll(wait, 5*e2eTick, func() bool { return tokenState(t, env, botID) == want }) {
		t.Fatalf("bot %d token_state = %s, want %s", botID, tokenState(t, env, botID), want)
	}
}

// SVC-8: getUpdates answers 401 → polling stops, the group pauses with the binding kept and the
// registrant is told; forwarding a new token resumes service by itself.
func TestSVC8_TokenInvalidThenReplaced(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{Configure: zhNotices, UserBotSettings: roomySettings()})
	s := serveWithUserBot(t, env, 7008, testutil.GroupOptions{Members: []int64{500}})
	g, x := s.G, s.X
	dms := len(env.TG.Sent(g.Owner))

	env.TG.FailToken(x.Token, "getUpdates", 1, 401)
	env.TG.PushGroupText(g.ChatID, 500, "wake X up")
	waitTokenState(t, env, x.ID, store.UserBotTokenInvalid)
	if !testutil.Poll(wait, 5*e2eTick, func() bool { return env.TG.ActivePolls(x.Token) == 0 }) {
		t.Fatalf("X still has %d getUpdates open", env.TG.ActivePolls(x.Token))
	}
	polls := len(env.TG.CallsFor(x.Token, "getUpdates"))

	sb := getServiceBot(t, s.Owner, g.ID)
	if sb.Serving || str(sb.NotServingReason) != "token_invalid" || sb.Current == nil || sb.Current.Kind != "user" || i64(sb.Current.BotID) != x.ID {
		t.Fatalf("service bot after 401: %+v, want bound to X, serving=false, token_invalid", sb)
	}
	want := "你登记的 bot @" + x.Username + " 的 token 失效了，它服务的群已暂停。请在 BotFather 里重新生成 token 后转发给我。"
	if got := waitReply(t, env, g.Owner, dms+1); got != want {
		t.Fatalf("registrant DM %q, want %q", got, want)
	}

	fresh := userBot{ID: x.ID, Token: botToken(x.ID) + "2", Username: x.Username}
	env.TG.RegisterBot(faketg.BotSpec{Token: fresh.Token, ID: fresh.ID, Username: fresh.Username})
	forwardFrom(env, g.Owner, "zh", botFatherOrigin(), faketg.BotFatherTokenText(fresh.Token))
	if got, want := waitReply(t, env, g.Owner, dms+2), "✅ 已为 @"+x.Username+" 换上新的 token。建议删掉刚才那条转发消息。"; got != want {
		t.Fatalf("reply %q, want %q", got, want)
	}
	sb = getServiceBot(t, s.Owner, g.ID)
	if !sb.Serving || sb.NotServingReason != nil {
		t.Fatalf("after the new token serving=%v reason=%s, want true/<nil>", sb.Serving, str(sb.NotServingReason))
	}
	bp.CommitMain(t, env, g.ID, s.Owner.TelegramID, bp.Chain(bp.Message, bp.Record()))
	env.TG.PushGroupText(g.ChatID, 500, "back")
	rs := env.WaitRecords(t, g.ID, 1, wait)
	if i64(rs[0].BotID) != x.ID {
		t.Fatalf("record bot %d, want %d", i64(rs[0].BotID), x.ID)
	}
	env.Settle(t)
	if n := len(env.TG.CallsFor(x.Token, "getUpdates")); n != polls {
		t.Fatalf("the old token polled again: %d calls, had %d", n, polls)
	}
}

// SVC-8 variant: an action answers 401 → exactly one deleteMessage, token_invalid, and the main bot
// does not step in.
func TestSVC8_TokenInvalidOnAction(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	s := serveWithUserBot(t, env, 7018, testutil.GroupOptions{Members: []int64{500}})
	g, x := s.G, s.X
	bp.CommitMain(t, env, g.ID, s.Owner.TelegramID, bp.Chain(bp.Message, bp.Delete(), bp.Record()))

	env.TG.FailToken(x.Token, "deleteMessage", 5, 401)
	env.TG.PushGroupText(g.ChatID, 500, "spam")
	waitTokenState(t, env, x.ID, store.UserBotTokenInvalid)
	env.Settle(t)

	if n := len(env.TG.CallsFor(x.Token, "deleteMessage")); n != 1 {
		t.Fatalf("deleteMessage with X = %d, want 1", n)
	}
	if n := len(env.TG.Calls("deleteMessage")); n != 0 {
		t.Fatalf("deleteMessage with the main bot = %d, want 0", n)
	}
	if sb := getServiceBot(t, s.Owner, g.ID); sb.Serving || str(sb.NotServingReason) != "token_invalid" {
		t.Fatalf("serving=%v reason=%s, want false/token_invalid", sb.Serving, str(sb.NotServingReason))
	}
}
