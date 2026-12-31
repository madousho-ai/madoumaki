//go:build integration

package servicebot

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/bot"
	"github.com/madousho-ai/madoumaki/internal/groups"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
	"github.com/madousho-ai/madoumaki/internal/userbots"
)

func botPath(id int64, rest string) string { return "/api/my/bots/" + strconv.FormatInt(id, 10) + rest }

// presentUserBot is the precondition without choosing X: the group is served by the instance bot
// and X, the owner's bot, is present and allowed.
func presentUserBot(t *testing.T, env *testutil.AppEnv, xID int64, o testutil.GroupOptions) servedByUserBot {
	t.Helper()
	g := env.ServeGroup(t, o)
	x := newUserBot(env, xID)
	register(t, env, g.Owner, x)
	joinGroup(t, env, x, g.ChatID, g.Owner)
	waitGrant(t, env, x.ID, g.ID, true)
	return servedByUserBot{G: g, X: x, Owner: env.Login(t, g.Owner)}
}

func requireInstanceBound(t *testing.T, c *testutil.Client, groupID int64) {
	t.Helper()
	sb := getServiceBot(t, c, groupID)
	if sb.Current == nil || sb.Current.Kind != "instance" || !sb.Serving {
		t.Fatalf("binding changed: %+v, want the instance bot, serving", sb)
	}
}

// SVC-10: choosing a user bot checks its membership live.
func TestSVC10_LiveMembershipCheck(t *testing.T) {
	env := testutil.StartApp(t, testutil.AppOptions{})
	s := presentUserBot(t, env, 7010, testutil.GroupOptions{})
	g, x := s.G, s.X
	choose := map[string]any{"kind": "user", "bot_id": x.ID}

	t.Run("check_fails", func(t *testing.T) {
		before := len(env.TG.Calls("getChatMember", g.ChatID))
		env.TG.FailToken(faketg.Token, "getChatMember", 1, http.StatusBadGateway)
		s.Owner.Put(t, testutil.GroupPath(g.ID, "service-bot"), choose).MustReason(t, http.StatusServiceUnavailable, "bot_check_failed")
		if n := len(env.TG.Calls("getChatMember", g.ChatID)) - before; n != 1 {
			t.Fatalf("getChatMember calls = %d, want 1", n)
		}
		requireInstanceBound(t, s.Owner, g.ID)
	})
	t.Run("left_unnoticed", func(t *testing.T) {
		env.TG.SetBotStatusFor(x.Token, g.ChatID, g.Owner, models.ChatMemberTypeLeft, false)
		s.Owner.Put(t, testutil.GroupPath(g.ID, "service-bot"), choose).MustReason(t, http.StatusConflict, "bot_absent")
		requireInstanceBound(t, s.Owner, g.ID)
		waitBotChat(t, env, x.ID, g.ChatID, store.BotStatusLeft)
	})
}

func waitOccupied(t *testing.T, env *testutil.AppEnv, botID int64, want bool) {
	t.Helper()
	got := func() bool {
		var b store.UserBot
		if err := env.DB.Where("bot_id = ?", botID).Take(&b).Error; err != nil {
			t.Fatal(err)
		}
		return b.OccupiedSince != nil
	}
	if !testutil.Poll(wait, 5*e2eTick, func() bool { return got() == want }) {
		t.Fatalf("bot %d occupied=%v, want %v", botID, got(), want)
	}
}

// SVC-11: lasting 409s mark the bot occupied (binding kept, no deleteWebhook); it recovers once the
// conflict is gone.
func TestSVC11_OccupiedAndRecovered(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{TuneBot: func(c *bot.Config) {
		c.OccupiedAfter, c.ConflictQuiet, c.OccupiedRetry = 300*time.Millisecond, 300*time.Millisecond, 10*time.Millisecond
	}})
	s := serveWithUserBot(t, env, 7011, testutil.GroupOptions{Members: []int64{500}})
	g, x := s.G, s.X

	env.TG.FailToken(x.Token, "getUpdates", 100000, http.StatusConflict)
	env.TG.PushGroupText(g.ChatID, 500, "end the long poll")
	waitOccupied(t, env, x.ID, true)
	sb := getServiceBot(t, s.Owner, g.ID)
	if sb.Serving || str(sb.NotServingReason) != "occupied" || sb.Current == nil || i64(sb.Current.BotID) != x.ID {
		t.Fatalf("while occupied: %+v, want bound to X, serving=false, occupied", sb)
	}
	if n := len(env.TG.CallsFor(x.Token, "deleteWebhook")); n != 0 {
		t.Fatalf("deleteWebhook with X = %d, want 0", n)
	}

	env.TG.ClearFailsFor(x.Token)
	// The bot manager reconciles every 5 s (not tunable); bots-changed messages stand in for that tick.
	if !testutil.Poll(wait, 50*e2eTick, func() bool {
		if err := env.Valkey.Publish(ctx(), "mdm:bots:changed", "").Err(); err != nil {
			t.Fatal(err)
		}
		var b store.UserBot
		if err := env.DB.Where("bot_id = ?", x.ID).Take(&b).Error; err != nil {
			t.Fatal(err)
		}
		return b.OccupiedSince == nil
	}) {
		t.Fatal("X stayed occupied after the conflict ended")
	}
	if sb := getServiceBot(t, s.Owner, g.ID); !sb.Serving {
		t.Fatalf("after recovery serving=false (%s)", str(sb.NotServingReason))
	}
	bp.CommitMain(t, env, g.ID, s.Owner.TelegramID, bp.Chain(bp.Message, bp.Record()))
	env.TG.PushGroupText(g.ChatID, 500, "back")
	if rs := env.WaitRecords(t, g.ID, 1, wait); i64(rs[0].BotID) != x.ID {
		t.Fatalf("record by bot %d, want %d", i64(rs[0].BotID), x.ID)
	}
	if n := len(env.TG.CallsFor(x.Token, "deleteWebhook")); n != 0 {
		t.Fatalf("deleteWebhook with X = %d, want 0", n)
	}
}

// SVC-11: four short 409s (about 0.7 s of backoff) stay below the 1 s window and are not taken for
// an occupied bot (41a2604).
func TestSVC11_ShortConflictsNotOccupied(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{TuneBot: func(c *bot.Config) {
		c.OccupiedAfter, c.ConflictQuiet = time.Second, time.Second
	}})
	s := serveWithUserBot(t, env, 7021, testutil.GroupOptions{Members: []int64{500}})
	g, x := s.G, s.X
	bp.CommitMain(t, env, g.ID, s.Owner.TelegramID, bp.Chain(bp.Message, bp.Record()))

	before := len(env.TG.CallsFor(x.Token, "getUpdates"))
	env.TG.FailToken(x.Token, "getUpdates", 4, http.StatusConflict)
	env.TG.PushGroupText(g.ChatID, 500, "one")
	// One long poll ends with "one", four calls fail, the fifth succeeds and waits.
	if n := len(env.TG.WaitForToken(x.Token, "getUpdates", before+5, wait)); n != before+5 {
		t.Fatalf("getUpdates calls = %d, want %d", n, before+5)
	}
	env.TG.PushGroupText(g.ChatID, 500, "two")
	env.WaitRecords(t, g.ID, 2, wait)
	waitOccupied(t, env, x.ID, false)
	if rs := recordsOf(t, env, g.ID); len(rs) != 2 || i64(rs[0].BotID) != x.ID || i64(rs[1].BotID) != x.ID {
		t.Fatalf("records %s, want two by X", brief(rs))
	}
}

// SVC-12: the registrant loses admin → grant off and unbound (lost_admin), one DM each to the
// registrant and the owner; a grant reopened by hand survives the next refresh.
func TestSVC12_LostAdmin(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{Configure: zhNotices, TuneGroups: func(o *groups.Options) { o.ManualCooldown = time.Millisecond }})
	const registrant = int64(20)
	g := env.ServeGroup(t, testutil.GroupOptions{Admins: []int64{registrant}})
	x := newUserBot(env, 7012)
	register(t, env, registrant, x)
	joinGroup(t, env, x, g.ChatID, g.Owner)
	waitGrant(t, env, x.ID, g.ID, true)
	owner := env.Login(t, g.Owner)
	chooseUser(t, owner, g.ID, x)
	regDMs, ownerDMs := len(env.TG.Sent(registrant)), len(env.TG.Sent(g.Owner))
	fg, _ := env.TG.Group(g.ChatID)

	refresh := func() {
		t.Helper()
		if env.Miniredis != nil {
			env.Miniredis.FastForward(time.Second)
		}
		var out struct {
			Result string `json:"result"`
		}
		owner.Post(t, testutil.GroupPath(g.ID, "refresh"), nil).MustStatus(t, http.StatusOK).JSON(t, &out)
		if out.Result != groups.RefreshDone {
			t.Fatalf("refresh result %q, want %q", out.Result, groups.RefreshDone)
		}
	}
	env.TG.SetMemberStatusSilently(g.ChatID, registrant, models.ChatMemberTypeMember)
	refresh()

	gr := grantOf(t, env, x.ID, g.ID)
	if gr == nil || gr.Allowed || str(gr.AutoOffReason) != "lost_admin" {
		t.Fatalf("grant %+v, want allowed=false auto_off_reason=lost_admin", gr)
	}
	sb := getServiceBot(t, owner, g.ID)
	if sb.Serving || sb.Current != nil || str(sb.UnboundReason) != "lost_admin" {
		t.Fatalf("service bot %+v, want unbound with lost_admin", sb)
	}
	wantReg := "你的 bot @" + x.Username + " 不再是群「" + fg.Title + "」的群服务 bot：登记人不再是本群的群主或群管理员。"
	wantOwner := "群「" + fg.Title + "」的群服务 bot @" + x.Username + " 已解绑：登记人不再是本群的群主或群管理员。请在网页上重新选择群服务 bot。"
	if got := waitReply(t, env, registrant, regDMs+1); got != wantReg {
		t.Fatalf("registrant DM %q, want %q", got, wantReg)
	}
	if got := waitReply(t, env, g.Owner, ownerDMs+1); got != wantOwner {
		t.Fatalf("owner DM %q, want %q", got, wantOwner)
	}

	env.Login(t, registrant).Put(t, botPath(x.ID, "/grant"), map[string]any{"group_id": g.ID, "allowed": true}).MustStatus(t, http.StatusNoContent)
	refresh()
	if gr := grantOf(t, env, x.ID, g.ID); gr == nil || !gr.Allowed {
		t.Fatalf("grant after the second refresh %+v, want allowed", gr)
	}
	env.Settle(t)
	if n, m := len(env.TG.Sent(registrant)), len(env.TG.Sent(g.Owner)); n != regDMs+1 || m != ownerDMs+1 {
		t.Fatalf("DMs registrant=%d owner=%d, want %d and %d", n, m, regDMs+1, ownerDMs+1)
	}
}

// SVC-13: the instance bot needs Root's grant in open mode; an allowlisted group that never chose
// is served implicitly; one that chose and unbound is not served.
func TestSVC13_InstanceBot(t *testing.T) {
	t.Parallel()
	t.Run("open_mode", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := presentGroup(t, env, 10, nil, []int64{500})
		owner := env.Login(t, g.Owner)
		instance := map[string]any{"kind": "instance", "bot_id": nil}
		owner.Put(t, testutil.GroupPath(g.ID, "service-bot"), instance).MustReason(t, http.StatusConflict, "instance_not_granted")
		env.Root(t).Put(t, "/api/root/groups/"+strconv.FormatInt(g.ID, 10)+"/instance-bot-grant", map[string]any{"exception": true}).MustStatus(t, http.StatusOK)
		sb := testutil.Do[serviceBot](t, owner, http.MethodPut, testutil.GroupPath(g.ID, "service-bot"), instance, http.StatusOK)
		if !sb.Serving {
			t.Fatalf("serving=false (%s) after Root's grant", str(sb.NotServingReason))
		}
		bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.Record()))
		env.TG.PushGroupText(g.ChatID, 500, "hi")
		if rs := env.WaitRecords(t, g.ID, 1, wait); i64(rs[0].BotID) != faketg.BotID {
			t.Fatalf("record by bot %d, want the main bot", i64(rs[0].BotID))
		}
	})
	t.Run("allowlist_implicit_then_unbound", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		chatID := testutil.NewChatID()
		root := env.Root(t)
		root.Put(t, "/api/root/access-mode", map[string]any{"mode": store.AccessModeAllowlist}).MustStatus(t, http.StatusOK)
		root.Post(t, "/api/root/allowlist", map[string]any{"chat_id": chatID}).MustStatus(t, http.StatusCreated)
		env.TG.NewGroup(chatID, "Allowlisted", models.ChatTypeSupergroup)
		env.TG.AddMemberSilently(chatID, 10, models.ChatMemberTypeOwner)
		env.TG.AddMemberSilently(chatID, 500, models.ChatMemberTypeMember)
		env.TG.AddBot(chatID, 10)
		env.TG.SetBotAdmin(chatID, true)
		row := env.WaitGroup(t, chatID, func(g *store.Group) bool { return g.BotStatus == store.BotStatusPresent && g.AdminsSyncedAt != nil })
		owner := env.Login(t, 10)

		sb := getServiceBot(t, owner, row.ID)
		if !sb.Implicit || !sb.Serving {
			t.Fatalf("never chosen: implicit=%v serving=%v, want true/true", sb.Implicit, sb.Serving)
		}
		bp.CommitMain(t, env, row.ID, owner.TelegramID, bp.Chain(bp.Message, bp.Record()))
		env.TG.PushGroupText(chatID, 500, "hi")
		if rs := env.WaitRecords(t, row.ID, 1, wait); i64(rs[0].BotID) != faketg.BotID {
			t.Fatalf("record by bot %d, want the main bot", i64(rs[0].BotID))
		}

		owner.Put(t, testutil.GroupPath(row.ID, "service-bot"), map[string]any{"kind": "instance", "bot_id": nil}).MustStatus(t, http.StatusOK)
		sb = testutil.Do[serviceBot](t, owner, http.MethodDelete, testutil.GroupPath(row.ID, "service-bot"), nil, http.StatusOK)
		if sb.Serving || sb.Implicit || str(sb.NotServingReason) != "unbound" {
			t.Fatalf("after unbinding: serving=%v implicit=%v reason=%s, want false/false/unbound", sb.Serving, sb.Implicit, str(sb.NotServingReason))
		}
		env.TG.PushGroupText(chatID, 500, "after")
		env.Settle(t)
		if rs := recordsOf(t, env, row.ID); len(rs) != 1 {
			t.Fatalf("records %s, want only the one before unbinding", brief(rs))
		}
	})
}

// SVC-14: registration limits.
func TestSVC14_RegistrationLimits(t *testing.T) {
	t.Parallel()
	t.Run("per_minute_default", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		a, b, c := newUserBot(env, 7041), newUserBot(env, 7042), newUserBot(env, 7043)
		register(t, env, 20, a)
		register(t, env, 20, b)
		n := len(env.TG.Sent(20))
		forwardToken(env, 20, c)
		if got, want := waitReply(t, env, 20, n+1), "登记太频繁，请稍后再试。"; got != want {
			t.Fatalf("third registration reply %q, want %q", got, want)
		}
		if n := len(env.TG.CallsFor(c.Token, "getMe")); n != 0 {
			t.Fatalf("getMe for the rate-limited token = %d, want 0", n)
		}
		if n := countUserBots(t, env); n != 2 {
			t.Fatalf("user bots = %d, want 2", n)
		}
	})
	t.Run("per_user", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{UserBotSettings: roomySettings()})
		register(t, env, 20, newUserBot(env, 7044))
		register(t, env, 20, newUserBot(env, 7045))
		third := newUserBot(env, 7046)
		n := len(env.TG.Sent(20))
		forwardToken(env, 20, third)
		if got, want := waitReply(t, env, 20, n+1), "你最多能登记 2 个 bot，已到上限。"; got != want {
			t.Fatalf("third bot reply %q, want %q", got, want)
		}
		if n := countUserBots(t, env); n != 2 {
			t.Fatalf("user bots = %d, want 2", n)
		}
	})
	t.Run("per_day", func(t *testing.T) {
		t.Parallel()
		clk := testutil.NewClock()
		clk.Set(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
		env := testutil.StartApp(t, testutil.AppOptions{Clock: clk, UserBotSettings: &userbots.Settings{
			RegisterPerMinute: 60, RegisterPerDay: 10, TotalLimit: 200, PerUserLimit: 100, RecycleDays: 30}})
		for i := range int64(10) {
			register(t, env, 20, newUserBot(env, 7050+i))
		}
		eleventh := newUserBot(env, 7060)
		n := len(env.TG.Sent(20))
		forwardToken(env, 20, eleventh)
		if got, want := waitReply(t, env, 20, n+1), "今天的登记次数已用完（每天 10 次），请明天再试。"; got != want {
			t.Fatalf("eleventh registration reply %q, want %q", got, want)
		}
		if n := countUserBots(t, env); n != 10 {
			t.Fatalf("user bots = %d, want 10", n)
		}
	})
}

type myBots struct {
	Items []struct {
		BotID int64  `json:"bot_id"`
		State string `json:"state"`
	} `json:"items"`
}

// SVC-15: disable, ban and transfer.
func TestSVC15_DisableBanTransfer(t *testing.T) {
	t.Parallel()
	t.Run("disable_survives_reregistration", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{UserBotSettings: roomySettings()})
		s := serveWithUserBot(t, env, 7070, testutil.GroupOptions{})
		g, x := s.G, s.X
		env.Root(t).Put(t, "/api/root/bots/"+strconv.FormatInt(x.ID, 10)+"/disabled", map[string]any{"disabled": true}).MustStatus(t, http.StatusOK)
		if sb := getServiceBot(t, s.Owner, g.ID); sb.Serving || sb.Current != nil || str(sb.UnboundReason) != "disabled" {
			t.Fatalf("after disabling: %+v, want unbound with disabled", sb)
		}
		s.Owner.Delete(t, botPath(x.ID, "")).MustStatus(t, http.StatusNoContent)
		if n := countUserBots(t, env); n != 0 {
			t.Fatalf("user bots after delete = %d, want 0", n)
		}
		register(t, env, g.Owner, x)
		l := testutil.Do[myBots](t, s.Owner, http.MethodGet, "/api/my/bots", nil, http.StatusOK)
		if len(l.Items) != 1 || l.Items[0].BotID != x.ID || l.Items[0].State != "disabled" {
			t.Fatalf("my bots %+v, want X disabled", l.Items)
		}
	})
	t.Run("ban_survives_account_loss", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{UserBotSettings: roomySettings()})
		x := newUserBot(env, 7071)
		env.Login(t, 20)
		env.Root(t).Put(t, "/api/root/bot-registrants/20", map[string]any{"banned": true, "bot_limit": nil}).MustStatus(t, http.StatusOK)
		forwardToken(env, 20, x)
		const banned = "你已被禁止登记 bot。如有疑问请联系本实例的 Root。"
		if got := waitReply(t, env, 20, 1); got != banned {
			t.Fatalf("reply %q, want %q", got, banned)
		}
		// There is no account deletion in the product; the row is removed as an operator would.
		if err := env.DB.Exec("DELETE FROM users WHERE telegram_id = ?", 20).Error; err != nil {
			t.Fatal(err)
		}
		env.Login(t, 20)
		forwardToken(env, 20, x)
		if got := waitReply(t, env, 20, 2); got != banned {
			t.Fatalf("reply after the new account %q, want %q", got, banned)
		}
		if n := countUserBots(t, env); n != 0 {
			t.Fatalf("user bots = %d, want 0", n)
		}
	})
	t.Run("transfer", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{UserBotSettings: roomySettings()})
		const other = int64(21)
		s := serveWithUserBot(t, env, 7072, testutil.GroupOptions{})
		g, x := s.G, s.X
		env.Login(t, other)
		fresh := userBot{ID: x.ID, Token: botToken(x.ID) + "9", Username: x.Username}
		env.TG.RegisterBot(faketg.BotSpec{Token: fresh.Token, ID: fresh.ID, Username: fresh.Username})
		try := func(n int, want string) {
			t.Helper()
			forwardFrom(env, other, "zh", botFatherOrigin(), faketg.BotFatherTokenText(fresh.Token))
			if got := waitReply(t, env, other, n); got != want {
				t.Fatalf("reply %d %q, want %q", n, got, want)
			}
		}
		try(1, "这个 bot 已由别人登记，而且仍然有效。")
		env.TG.FailToken(x.Token, "getMe", 1, http.StatusInternalServerError)
		try(2, "暂时无法向 Telegram 确认这个 bot，请稍后再试。")
		if sb := getServiceBot(t, s.Owner, g.ID); !sb.Serving || sb.Current == nil || i64(sb.Current.BotID) != x.ID {
			t.Fatalf("binding changed before the transfer: %+v", sb)
		}
		env.TG.FailToken(x.Token, "getMe", 1, http.StatusUnauthorized)
		try(3, "✅ 已登记 @"+x.Username+"，它原来的使用权和绑定都已清空。建议删掉刚才那条转发消息。")

		var b store.UserBot
		if err := env.DB.Where("bot_id = ?", x.ID).Take(&b).Error; err != nil {
			t.Fatal(err)
		}
		if b.OwnerTgID != other {
			t.Fatalf("owner = %d, want %d", b.OwnerTgID, other)
		}
		if sb := getServiceBot(t, s.Owner, g.ID); sb.Serving || sb.Current != nil || str(sb.UnboundReason) != "transferred" {
			t.Fatalf("after transfer: %+v, want unbound with transferred", sb)
		}
		var grants int64
		if err := env.DB.Model(&store.UserBotGrant{}).Where("bot_id = ?", x.ID).Count(&grants).Error; err != nil {
			t.Fatal(err)
		}
		if grants != 0 {
			t.Fatalf("grants after transfer = %d, want 0", grants)
		}
	})
}
