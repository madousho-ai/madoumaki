//go:build integration

package servicebot

import (
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
	"github.com/madousho-ai/madoumaki/internal/userbots"
)

func roomySettings() *userbots.Settings {
	return &userbots.Settings{RegisterPerMinute: 60, RegisterPerDay: 1000, TotalLimit: 200, PerUserLimit: 2, RecycleDays: 30}
}

// SVC-5: every refused registration answers with its fixed text, stores no bot and never polls the
// token.
func TestSVC5_RegistrationRefused(t *testing.T) {
	env := testutil.StartApp(t, testutil.AppOptions{UserBotSettings: roomySettings()})
	valid := newUserBot(env, 7005)
	mainLike := "123456:AAmain" + strings.Repeat("y", 30)
	// Registered in faketg so the call is counted; its getMe answers 401 (a retry would be seen).
	unknown := newUserBot(env, 7099)
	env.TG.FailToken(unknown.Token, "getMe", 5, 401)

	userOrigin := &models.MessageOrigin{Type: models.MessageOriginTypeUser, MessageOriginUser: &models.MessageOriginUser{
		Type: models.MessageOriginTypeUser, SenderUser: models.User{ID: 55, FirstName: "Mallory", Username: "BotFather"}}}
	hidden := &models.MessageOrigin{Type: models.MessageOriginTypeHiddenUser, MessageOriginHiddenUser: &models.MessageOriginHiddenUser{
		Type: models.MessageOriginTypeHiddenUser, SenderUserName: "BotFather"}}
	newBot := faketg.BotFatherNewBotText(valid.Username, valid.Token)

	cases := []struct {
		name    string
		from    int64
		account bool
		send    func(from int64)
		want    string
	}{
		{"no_account", 31, false, func(f int64) { forwardFrom(env, f, "zh", botFatherOrigin(), newBot) },
			"请先在网页上用 Telegram 登录一次 Madoumaki，再转发。"},
		{"hidden_origin", 32, true, func(f int64) { forwardFrom(env, f, "zh", hidden, newBot) },
			"看不到这条消息的转发来源。请直接转发 BotFather 发给你的那条 token 消息。"},
		{"origin_plain_user", 33, true, func(f int64) { forwardFrom(env, f, "zh", userOrigin, newBot) },
			"这条消息不是 BotFather 发的。请转发 BotFather 发给你的那条 token 消息。"},
		{"typed_token", 34, true, func(f int64) { env.TG.PushPrivateTo(faketg.Token, f, "zh", valid.Token) },
			"这条消息不是 BotFather 发的。请转发 BotFather 发给你的那条 token 消息。"},
		{"zero_tokens", 35, true, func(f int64) { forwardFrom(env, f, "zh", botFatherOrigin(), "Done! no token in here") },
			"消息里没有找到恰好一个 token。请转发 BotFather 发来的那条 token 消息，不要改动。"},
		{"two_tokens", 36, true, func(f int64) {
			forwardFrom(env, f, "zh", botFatherOrigin(), newBot+"\n"+botToken(7098))
		}, "消息里没有找到恰好一个 token。请转发 BotFather 发来的那条 token 消息，不要改动。"},
		{"main_bot", 37, true, func(f int64) { forwardFrom(env, f, "zh", botFatherOrigin(), faketg.BotFatherTokenText(mainLike)) },
			"不能登记本实例自己的 bot。"},
		{"token_401", 38, true, func(f int64) {
			forwardFrom(env, f, "zh", botFatherOrigin(), faketg.BotFatherNewBotText(unknown.Username, unknown.Token))
		}, "Telegram 不认这个 token。请在 BotFather 里重新生成后再转发。"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.account {
				env.Login(t, c.from)
			}
			c.send(c.from)
			if got := waitReply(t, env, c.from, 1); got != c.want {
				t.Fatalf("reply %q, want %q", got, c.want)
			}
		})
	}
	env.Settle(t)
	if n := countUserBots(t, env); n != 0 {
		t.Fatalf("user_bots rows = %d, want 0", n)
	}
	for _, tok := range []string{valid.Token, unknown.Token, mainLike, botToken(7098)} {
		if n := len(env.TG.CallsFor(tok, "getUpdates")); n != 0 {
			t.Fatalf("getUpdates with %s = %d, want 0", tok, n)
		}
	}
	if n := len(env.TG.CallsFor(unknown.Token, "getMe")); n != 1 {
		t.Fatalf("getMe with the 401 token = %d, want 1 (no retry after 401)", n)
	}
	if n := len(env.TG.CallsFor(valid.Token, "getMe")); n != 0 {
		t.Fatalf("getMe with the valid token = %d, want 0 (every refusal comes before the Telegram check)", n)
	}
}
