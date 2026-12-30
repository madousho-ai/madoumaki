//go:build integration

package groups_test

import (
	"net/http"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// GRP-1 (P1, 双库)
func TestGRP1_JoinKickRejoin(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const chat = int64(-1002000000001)
	newGroup(env, chat, "Alpha", 10)
	env.TG.AddMemberSilently(chat, 11, models.ChatMemberTypeAdministrator)

	env.TG.AddBot(chat, 10)
	env.WaitGroup(t, chat, func(g *store.Group) bool { return g.BotStatus == store.BotStatusPresent && g.AdminsSyncedAt != nil })
	list := rootGroups(t, env)
	if len(list) != 1 {
		t.Fatalf("root groups = %+v, want one", list)
	}
	first := list[0]
	if first.ChatID != chat || first.Title != "Alpha" || first.Type != "supergroup" || first.BotStatus != "present" ||
		first.Serving || first.LeftAt != nil || first.AddedBy == nil || *first.AddedBy != (addedBy{10, "u10"}) {
		t.Fatalf("registered group = %+v", first)
	}

	env.TG.KickBot(chat, 10)
	env.WaitGroup(t, chat, func(g *store.Group) bool { return g.BotStatus == store.BotStatusLeft })
	list = rootGroups(t, env)
	if len(list) != 1 || list[0].ID != first.ID || list[0].BotStatus != "left" || list[0].LeftAt == nil {
		t.Fatalf("after kick: %+v", list)
	}

	env.TG.AddBot(chat, 11)
	env.WaitGroup(t, chat, func(g *store.Group) bool { return g.BotStatus == store.BotStatusPresent })
	env.Settle(t)
	list = rootGroups(t, env)
	if len(list) != 1 || list[0].ID != first.ID || list[0].BotStatus != "present" || list[0].LeftAt != nil ||
		list[0].AddedBy == nil || *list[0].AddedBy != (addedBy{11, "u11"}) {
		t.Fatalf("after re-add by 11: %+v", list)
	}
	if n := countGroups(t, env); n != 1 {
		t.Fatalf("%d group rows, want 1", n)
	}
}

// GRP-2 (P1, 按代码 1d5497f)
func TestGRP2_OpenModeNeedsGrantAndChoice(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const chat = int64(-1002000000002)
	newGroup(env, chat, "Beta", 10)
	env.TG.AddBot(chat, 10)
	g := env.WaitGroup(t, chat, func(g *store.Group) bool { return g.BotStatus == store.BotStatusPresent && g.AdminsSyncedAt != nil })
	owner := env.Login(t, 10)

	reason := func(want string) {
		t.Helper()
		b := testutil.Do[groupBody](t, owner, http.MethodGet, path(g.ID), nil, http.StatusOK)
		if b.Serving || b.NotServingReason == nil || *b.NotServingReason != want {
			t.Fatalf("group = serving %v, reason %v; want not serving because %s", b.Serving, b.NotServingReason, want)
		}
	}
	reason("none_selected")
	if l := rootGroups(t, env); len(l) != 1 || l[0].Serving {
		t.Fatalf("root list = %+v, want one group not serving", l)
	}

	env.Root(t).Put(t, "/api/root/groups/"+itoa(g.ID)+"/instance-bot-grant", map[string]any{"exception": true}).MustStatus(t, http.StatusOK)
	reason("none_selected")

	var sb struct {
		Serving          bool    `json:"serving"`
		NotServingReason *string `json:"not_serving_reason"`
	}
	owner.Put(t, path(g.ID)+"/service-bot", map[string]any{"kind": "instance", "bot_id": nil}).MustStatus(t, http.StatusOK).JSON(t, &sb)
	if !sb.Serving || sb.NotServingReason != nil {
		t.Fatalf("service-bot answer = %+v, want serving", sb)
	}
	b := testutil.Do[groupBody](t, owner, http.MethodGet, path(g.ID), nil, http.StatusOK)
	if !b.Serving || b.NotServingReason != nil {
		t.Fatalf("group after both steps = %+v", b)
	}
	if l := rootGroups(t, env); len(l) != 1 || !l[0].Serving {
		t.Fatalf("root list = %+v, want serving", l)
	}
}

// GRP-2 continued: without Root's grant the instance bot cannot even be chosen.
func TestGRP2_ChoiceWithoutGrant(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const chat = int64(-1002000000003)
	newGroup(env, chat, "Gamma", 10)
	env.TG.AddBot(chat, 10)
	g := env.WaitGroup(t, chat, func(g *store.Group) bool { return g.AdminsSyncedAt != nil })
	owner := env.Login(t, 10)
	owner.Put(t, path(g.ID)+"/service-bot", map[string]any{"kind": "instance", "bot_id": nil}).MustReason(t, http.StatusConflict, "instance_not_granted")
	b := testutil.Do[groupBody](t, owner, http.MethodGet, path(g.ID), nil, http.StatusOK)
	if b.Serving || b.NotServingReason == nil || *b.NotServingReason != "none_selected" {
		t.Fatalf("group = %+v, want still none_selected", b)
	}
}

// GRP-3 (P1, 双库)
func TestGRP3_MigrationMessagesInAnyOrder(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		newFirst  bool
		duplicate bool
	}{{"old first", false, false}, {"new first", true, false}, {"duplicated", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := testutil.StartApp(t, testutil.AppOptions{})
			const oldID, newID = int64(-4003001), int64(-1004003001)
			g := env.ServeGroup(t, testutil.GroupOptions{ChatID: oldID, Title: "Basic"})

			env.TG.Migrate(oldID, newID, c.newFirst)
			if c.duplicate {
				env.TG.PushGroupMessage(oldID, models.Message{MigrateToChatID: newID})
				env.TG.PushGroupMessage(newID, models.Message{MigrateFromChatID: oldID})
				env.TG.PushGroupMessage(oldID, models.Message{MigrateToChatID: newID})
			}
			env.WaitGroup(t, newID, nil)
			env.Settle(t)

			list := rootGroups(t, env)
			if len(list) != 1 || list[0].ID != g.ID || list[0].ChatID != newID || list[0].Type != "supergroup" || list[0].BotStatus != "present" {
				t.Fatalf("root groups after migration = %+v, want only id %d on chat %d", list, g.ID, newID)
			}
			if n := countGroups(t, env); n != 1 {
				t.Fatalf("%d group rows, want 1", n)
			}
			owner := env.Login(t, g.Owner)
			if b := testutil.Do[groupBody](t, owner, http.MethodGet, path(g.ID), nil, http.StatusOK); b.ChatID != newID || !b.Serving {
				t.Fatalf("group after migration = %+v", b)
			}
		})
	}
}

// GRP-4 (P1, dfa116c): every migration message was lost (bot down for over a day).
func TestGRP4_LostMigrationInAllowlistMode(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const oldID, newID = int64(-4004001), int64(-1004004001)
	g := env.ServeGroup(t, testutil.GroupOptions{ChatID: oldID, Title: "Basic", Allowlist: true})

	env.TG.MigrateSilently(oldID, newID)
	env.TG.PushGroupText(newID, g.Owner, "hello from the supergroup")
	env.WaitGroup(t, newID, nil)
	env.Settle(t)

	list := rootGroups(t, env)
	if len(list) != 1 || list[0].ID != g.ID || list[0].ChatID != newID || list[0].BotStatus != "present" {
		t.Fatalf("root groups = %+v, want only id %d on chat %d", list, g.ID, newID)
	}
	if n := len(calls(env, "leaveChat", newID)) + len(calls(env, "leaveChat", oldID)); n != 0 {
		t.Fatalf("leaveChat called %d times, want 0", n)
	}
	if n := len(calls(env, "sendMessage", newID)); n != 0 {
		t.Fatalf("sendMessage to the supergroup %d times, want 0", n)
	}
	al := allowlist(t, env)
	if len(al) != 1 || al[0].ChatID != newID {
		t.Fatalf("allowlist = %+v, want the new chat ID only", al)
	}
	owner := env.Login(t, g.Owner)
	if b := testutil.Do[groupBody](t, owner, http.MethodGet, path(g.ID), nil, http.StatusOK); !b.Serving {
		t.Fatalf("group after the lost migration = %+v, want serving", b)
	}
}

// GRP-16 (P3)
func TestGRP16_ChannelIsLeft(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const channel = int64(-1002000016001)
	env.TG.NewGroup(channel, "News", models.ChatTypeChannel)
	env.TG.AddMemberSilently(channel, 10, models.ChatMemberTypeOwner)
	env.TG.AddBot(channel, 10)
	left := waitCalls(t, env, "leaveChat", channel, 1)
	env.Settle(t)
	if len(left) != 1 || len(calls(env, "leaveChat", channel)) != 1 {
		t.Fatalf("leaveChat calls = %d, want 1", len(calls(env, "leaveChat", channel)))
	}
	if l := rootGroups(t, env); len(l) != 0 {
		t.Fatalf("root groups = %+v, want none", l)
	}
}

// GRP-16 (P3): an unregistered group that keeps talking is probed at most once per 60s.
func TestGRP16_UnregisteredGroupProbedOnce(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const chat = int64(-1002000016002)
	newGroup(env, chat, "Quiet", 10)
	for range 4 {
		env.TG.PushGroupText(chat, 10, "hi")
	}
	waitCalls(t, env, "getChatAdministrators", chat, 1)
	// Adding the bot afterwards registers the group, so Settle can wait on the chat's queue and the
	// four messages are known to be handled; the join itself syncs once more.
	env.TG.AddBot(chat, 10)
	env.WaitGroup(t, chat, func(g *store.Group) bool { return g.AdminsSyncedAt != nil })
	env.Settle(t)
	if n := len(calls(env, "getChatAdministrators", chat)); n != 2 {
		t.Fatalf("getChatAdministrators calls = %d, want 1 probe for 4 messages plus 1 join sync", n)
	}
	if n := len(calls(env, "leaveChat", chat)); n != 0 {
		t.Fatalf("leaveChat calls = %d, want 0", n)
	}
}
