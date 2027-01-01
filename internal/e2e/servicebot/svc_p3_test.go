//go:build integration

package servicebot

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/userbots"
)

func userBotExists(t *testing.T, env *testutil.AppEnv, botID int64) bool {
	t.Helper()
	var n int64
	if err := env.DB.Model(&store.UserBot{}).Where("bot_id = ?", botID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func userExists(t *testing.T, env *testutil.AppEnv, tgID int64) bool {
	t.Helper()
	var n int64
	if err := env.DB.Model(&store.User{}).Where("telegram_id = ?", tgID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func groupRow(t *testing.T, env *testutil.AppEnv, id int64) store.Group {
	t.Helper()
	var g store.Group
	if err := env.DB.Take(&g, id).Error; err != nil {
		t.Fatal(err)
	}
	return g
}

// SVC-16: recycling after 30 days.
func TestSVC16_Recycle(t *testing.T) {
	t.Parallel()
	t.Run("thirty_days", func(t *testing.T) {
		t.Parallel()
		clk := testutil.NewClock()
		env := testutil.StartApp(t, testutil.AppOptions{Clock: clk, Configure: zhNotices, UserBotSettings: roomySettings()})
		const idleOwner, idleAccount = int64(20), int64(30)
		inUse := serveWithUserBot(t, env, 7080, testutil.GroupOptions{Admins: []int64{idleOwner}})
		dead := serveWithUserBot(t, env, 7081, testutil.GroupOptions{Members: []int64{500}})
		env.TG.FailToken(dead.X.Token, "getUpdates", 1, http.StatusUnauthorized)
		env.TG.PushGroupText(dead.G.ChatID, 500, "wake")
		waitTokenState(t, env, dead.X.ID, store.UserBotTokenInvalid)
		idle := newUserBot(env, 7082)
		register(t, env, idleOwner, idle)
		rootBot := newUserBot(env, 7083)
		register(t, env, testutil.RootID, rootBot)
		env.Login(t, idleAccount)
		env.Settle(t)
		idleDMs := len(env.TG.Sent(idleOwner))

		if err := env.UserBots.Recycle(ctx()); err != nil {
			t.Fatal(err)
		}
		if g := groupRow(t, env, dead.G.ID); g.ServiceBotKind != store.ServiceBotKindUser || g.ServiceBotDownSince == nil {
			t.Fatalf("first run: dead group kind=%s down_since=%v, want still bound with a start point", g.ServiceBotKind, g.ServiceBotDownSince)
		}
		if !userBotExists(t, env, idle.ID) || !userExists(t, env, idleAccount) {
			t.Fatal("first run deleted something before 30 days")
		}

		clk.Advance(31 * 24 * time.Hour)
		if err := env.UserBots.Recycle(ctx()); err != nil {
			t.Fatal(err)
		}
		if g := groupRow(t, env, dead.G.ID); g.ServiceBotKind != store.ServiceBotKindNone || str(g.UnboundReason) != "dead_binding" {
			t.Fatalf("dead group kind=%s unbound_reason=%s, want none/dead_binding", g.ServiceBotKind, str(g.UnboundReason))
		}
		if userBotExists(t, env, idle.ID) {
			t.Fatal("the idle bot was kept")
		}
		if !userExists(t, env, idleOwner) {
			t.Fatal("the idle bot's registrant (a group admin) was deleted")
		}
		if userExists(t, env, idleAccount) {
			t.Fatal("the idle account was kept")
		}
		if !userBotExists(t, env, inUse.X.ID) || groupRow(t, env, inUse.G.ID).ServiceBotKind != store.ServiceBotKindUser {
			t.Fatal("the bot in use or its binding was touched")
		}
		if !userBotExists(t, env, rootBot.ID) || !userExists(t, env, testutil.RootID) {
			t.Fatal("Root's bot or account was recycled")
		}
		want := "你的 bot @" + idle.Username + " 长期没有群使用，已被回收。需要时可以重新登记。"
		if got := waitReply(t, env, idleOwner, idleDMs+1); got != want {
			t.Fatalf("recycle DM %q, want %q", got, want)
		}
	})
	t.Run("zero_days_never", func(t *testing.T) {
		t.Parallel()
		clk := testutil.NewClock()
		env := testutil.StartApp(t, testutil.AppOptions{Clock: clk, UserBotSettings: &userbots.Settings{
			RegisterPerMinute: 60, RegisterPerDay: 1000, TotalLimit: 200, PerUserLimit: 2, RecycleDays: 0}})
		idle := newUserBot(env, 7084)
		register(t, env, 20, idle)
		env.Login(t, 30)
		clk.Advance(400 * 24 * time.Hour)
		if err := env.UserBots.Recycle(ctx()); err != nil {
			t.Fatal(err)
		}
		if !userBotExists(t, env, idle.ID) || !userExists(t, env, 20) || !userExists(t, env, 30) {
			t.Fatal("recycle_days=0 still deleted something")
		}
	})
}

type myBotDetail struct {
	Chats []struct {
		ChatID      int64   `json:"chat_id"`
		GroupID     *int64  `json:"group_id"`
		Status      string  `json:"status"`
		Unavailable *string `json:"unavailable"`
	} `json:"chats"`
}

// SVC-17: a migration keeps binding and grant; X alone in a chat without the main bot registers
// nothing and leaves nothing.
func TestSVC17_MigrationAndForeignChat(t *testing.T) {
	t.Parallel()
	t.Run("migration_keeps_binding", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		oldID, newID := int64(-5000000000-7090), testutil.NewChatID()
		s := serveWithUserBot(t, env, 7090, testutil.GroupOptions{ChatID: oldID, Members: []int64{500}})
		g, x := s.G, s.X
		bp.CommitMain(t, env, g.ID, s.Owner.TelegramID, bp.Chain(bp.Message, bp.Record()))
		env.TG.Migrate(oldID, newID, false)
		row := env.WaitGroup(t, newID, nil)
		if row.ID != g.ID {
			t.Fatalf("migrated group id %d, want %d", row.ID, g.ID)
		}
		sb := getServiceBot(t, s.Owner, g.ID)
		if !sb.Serving || sb.Current == nil || i64(sb.Current.BotID) != x.ID {
			t.Fatalf("after migration %+v, want served by X", sb)
		}
		if gr := grantOf(t, env, x.ID, g.ID); gr == nil || !gr.Allowed {
			t.Fatalf("grant after migration %+v, want allowed", gr)
		}
		env.TG.PushGroupText(newID, 500, "after migration")
		if rs := env.WaitRecords(t, g.ID, 1, wait); i64(rs[0].BotID) != x.ID {
			t.Fatalf("record by %d, want X", i64(rs[0].BotID))
		}
	})
	t.Run("chat_without_main_bot", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		x := newUserBot(env, 7091)
		register(t, env, 10, x)
		chatID := testutil.NewChatID()
		env.TG.NewGroup(chatID, "Foreign", models.ChatTypeSupergroup)
		env.TG.AddMemberSilently(chatID, 10, models.ChatMemberTypeOwner)
		env.TG.SetBotStatusFor(x.Token, chatID, 10, models.ChatMemberTypeAdministrator, true)
		waitBotChat(t, env, x.ID, chatID, store.BotStatusPresent)
		env.TG.PushGroupText(chatID, 10, "hello")
		env.Settle(t)

		var n int64
		if err := env.DB.Model(&store.Group{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("groups rows for the foreign chat = %d, want 0", n)
		}
		if err := env.DB.Model(&store.AdmissionRequest{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("admission requests = %d, want 0", n)
		}
		if c := len(env.TG.CallsFor(x.Token, "leaveChat")) + len(env.TG.Calls("leaveChat", chatID)); c != 0 {
			t.Fatalf("leaveChat calls = %d, want 0", c)
		}
		d := testutil.Do[myBotDetail](t, env.Login(t, 10), http.MethodGet, botPath(x.ID, ""), nil, http.StatusOK)
		if len(d.Chats) != 1 || d.Chats[0].ChatID != chatID || d.Chats[0].GroupID != nil || str(d.Chats[0].Unavailable) != "main_bot_absent" {
			t.Fatalf("bot detail chats %+v, want the foreign chat with unavailable=main_bot_absent", d.Chats)
		}
	})
}

type rootGroups struct {
	Items []struct {
		ID      int64 `json:"id"`
		Serving bool  `json:"serving"`
	} `json:"items"`
}

// SVC-18: the group detail (ServiceState) and the Root group list (ServingSQL) agree on serving for
// every state, in open and allowlist mode.
func TestSVC18_ServingAgrees(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{UserBotSettings: roomySettings()})
	root := env.Root(t)
	instance := env.ServeGroup(t, testutil.GroupOptions{})
	none := presentGroup(t, env, 10, nil, nil)
	revoked := env.ServeGroup(t, testutil.GroupOptions{})
	root.Put(t, "/api/root/groups/"+strconv.FormatInt(revoked.ID, 10)+"/instance-bot-grant", map[string]any{"exception": false}).MustStatus(t, http.StatusOK)
	user := serveWithUserBot(t, env, 7101, testutil.GroupOptions{Owner: 11})
	invalid := serveWithUserBot(t, env, 7102, testutil.GroupOptions{Owner: 12, Members: []int64{500}})
	env.TG.FailToken(invalid.X.Token, "getUpdates", 1, http.StatusUnauthorized)
	env.TG.PushGroupText(invalid.G.ChatID, 500, "wake")
	waitTokenState(t, env, invalid.X.ID, store.UserBotTokenInvalid)
	absent := serveWithUserBot(t, env, 7103, testutil.GroupOptions{Owner: 13})
	env.TG.SetBotStatusFor(absent.X.Token, absent.G.ChatID, 13, models.ChatMemberTypeLeft, true)
	waitBotChat(t, env, absent.X.ID, absent.G.ChatID, store.BotStatusLeft)
	unbound := env.ServeGroup(t, testutil.GroupOptions{Owner: 14})
	env.Login(t, 14).Delete(t, testutil.GroupPath(unbound.ID, "service-bot")).MustStatus(t, http.StatusOK)
	env.Settle(t)

	check := func(mode string, want map[int64]bool) {
		t.Helper()
		list := testutil.Do[rootGroups](t, root, http.MethodGet, "/api/root/groups?limit=100", nil, http.StatusOK)
		got := map[int64]bool{}
		for _, it := range list.Items {
			got[it.ID] = it.Serving
		}
		for id, w := range want {
			var d struct {
				Serving bool `json:"serving"`
			}
			root.Get(t, testutil.GroupPath(id)).MustStatus(t, http.StatusOK).JSON(t, &d)
			if l, ok := got[id]; !ok || l != w || d.Serving != w {
				t.Fatalf("%s: group %d list serving=%v (listed %v), detail serving=%v, want %v", mode, id, l, ok, d.Serving, w)
			}
		}
	}
	check("open", map[int64]bool{instance.ID: true, none.ID: false, revoked.ID: false, user.G.ID: true,
		invalid.G.ID: false, absent.G.ID: false, unbound.ID: false})

	root.Put(t, "/api/root/access-mode", map[string]any{"mode": store.AccessModeAllowlist}).MustStatus(t, http.StatusOK)
	// The switch allowlists every present group. none never chose: implicit instance bot; revoked
	// keeps Root's explicit "no".
	check("allowlist", map[int64]bool{instance.ID: true, none.ID: true, revoked.ID: false, user.G.ID: true,
		invalid.G.ID: false, absent.G.ID: false, unbound.ID: false})
}
