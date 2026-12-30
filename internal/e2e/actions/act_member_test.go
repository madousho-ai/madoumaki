//go:build integration

package actions

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/actions"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// ACT-2 (action-nodes).
func TestACT2_BanKeepsMemberOut(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const spammer = int64(500)
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{spammer}})
	owner := env.Login(t, g.Owner)
	env.EnableBlueprint(t, owner, g.ID, "ban", bp.Chain(bp.Message, bp.Ban()))

	env.TG.PushGroupText(g.ChatID, spammer, "spam")
	env.Settle(t)

	if got, want := callCounts(env.TG, g.ChatID), map[string]int{"banChatMember": 1}; !maps.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	if uid := env.TG.Calls("banChatMember", g.ChatID)[0].Params["user_id"]; uid != "500" {
		t.Errorf("banChatMember user_id %q, want 500", uid)
	}
	logs := actionLogs(t, owner, g.ID)
	if len(logs) != 1 || logs[0].Action != "ban" || logs[0].Result != "ok" {
		t.Fatalf("action logs %+v, want one ban/ok", logs)
	}
	env.TG.JoinMember(g.ChatID, spammer, faketg.JoinOptions{})
	if got := memberStatus(t, env.TG, g.ChatID, spammer); got != string(models.ChatMemberTypeBanned) {
		t.Errorf("banned member status after trying to rejoin %q, want banned", got)
	}
}

// ACT-3 (action-nodes; basic groups use banChatMember to remove, §17).
func TestACT3_BasicGroup(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const kicked, muted = int64(500), int64(501)
	g := env.ServeGroup(t, testutil.GroupOptions{ChatID: -5001, Members: []int64{kicked, muted}})
	owner := env.Login(t, g.Owner)
	kick := env.EnableBlueprint(t, owner, g.ID, "kick", bp.Chain(bp.Message, bp.Kick()))

	env.TG.PushGroupText(g.ChatID, kicked, "x")
	env.Settle(t)
	if got, want := callCounts(env.TG, g.ChatID), map[string]int{"banChatMember": 1}; !maps.Equal(got, want) {
		t.Fatalf("kick in a basic group: calls %v, want %v", got, want)
	}
	if got := memberStatus(t, env.TG, g.ChatID, kicked); got != "left" {
		t.Errorf("kicked member status %q, want left", got)
	}

	owner.Patch(t, bpPath(g.ID, kick), map[string]any{"enabled": false}).MustStatus(t, http.StatusOK)
	env.EnableBlueprint(t, owner, g.ID, "mute", bp.Chain(bp.Message, bp.Mute(60)))
	env.TG.PushGroupText(g.ChatID, muted, "x")
	env.Settle(t)
	if got, want := callCounts(env.TG, g.ChatID), map[string]int{"banChatMember": 1}; !maps.Equal(got, want) {
		t.Errorf("mute in a basic group: calls %v, want %v (no restrictChatMember)", got, want)
	}

	logs := actionLogs(t, owner, g.ID)
	if len(logs) != 2 {
		t.Fatalf("action logs %+v, want 2", logs)
	}
	if logs[0].Action != "kick" || logs[0].Result != "ok" {
		t.Errorf("kick log %s/%s, want kick/ok", logs[0].Action, logs[0].Result)
	}
	if logs[1].Action != "mute" || logs[1].Result != "failed" || deref(logs[1].Reason) != "chat_unsupported" {
		t.Errorf("mute log %s/%s/%v, want mute/failed/chat_unsupported", logs[1].Action, logs[1].Result, deref(logs[1].Reason))
	}
}

func adminsIncluded() bp.Node {
	return bp.Source(bp.Message).Set("exclude", map[string]any{"admins": false, "bots": true, "channel_forwards": true})
}

// ACT-4 (action-nodes).
func TestACT4_KickAdminFails(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const admin = int64(20)
	g := env.ServeGroup(t, testutil.GroupOptions{Admins: []int64{admin}})
	owner := env.Login(t, g.Owner)
	id := env.EnableBlueprint(t, owner, g.ID, "kick", bp.ChainFrom(adminsIncluded(), bp.Kick().Ref("kick")))

	env.TG.PushGroupText(g.ChatID, admin, "x")
	env.Settle(t)

	if n := len(env.TG.Calls("unbanChatMember", g.ChatID)); n != 1 {
		t.Fatalf("unbanChatMember calls %d, want 1", n)
	}
	logs := actionLogs(t, owner, g.ID)
	if len(logs) != 1 || logs[0].Result != "failed" || deref(logs[0].Reason) != "target_is_admin" {
		t.Fatalf("action logs %+v, want one failed/target_is_admin", logs)
	}
	trs := traces(t, owner, g.ID, id)
	if len(trs) != 1 {
		t.Fatalf("traces %d, want 1 failed", len(trs))
	}
	if s := step(t, trs[0], "kick"); s.Error == nil || s.Error.Category != "action" || s.Error.Reason != "target_is_admin" {
		t.Errorf("kick step error %+v, want action/target_is_admin", s.Error)
	}
	if got := memberStatus(t, env.TG, g.ChatID, admin); got != string(models.ChatMemberTypeAdministrator) {
		t.Errorf("admin status %q, want administrator", got)
	}
}

// ACT-5 (action-nodes).
func TestACT5_MissingRightShownToOwner(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const member = int64(500)
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{member}})
	owner := env.Login(t, g.Owner)
	id := env.EnableBlueprint(t, owner, g.ID, "del", bp.Chain(bp.Message, bp.Delete().Ref("del")))
	env.TG.SetBotRights(g.ChatID, faketg.Rights{Delete: false, Restrict: true, Invite: true, Send: true})

	env.TG.PushGroupText(g.ChatID, member, "x")
	env.Settle(t)

	trs := traces(t, owner, g.ID, id)
	if len(trs) != 1 {
		t.Fatalf("traces %d, want 1 failed", len(trs))
	}
	if trs[0].Outcome != "failed" {
		t.Errorf("outcome %q, want failed", trs[0].Outcome)
	}
	if s := step(t, trs[0], "del"); s.Status != "failed" || s.Error == nil || s.Error.Category != "action" || s.Error.Reason != "no_delete_right" {
		t.Errorf("delete step %s %+v, want failed action/no_delete_right", s.Status, s.Error)
	}
	fs := actionFailures(t, owner, g.ID)
	if len(fs) != 1 || fs[0].Source != "blueprint" || deref(fs[0].BlueprintID) != id || fs[0].Reason != "no_delete_right" || fs[0].Count != 1 {
		t.Fatalf("action failures %+v, want one blueprint %d no_delete_right count 1", fs, id)
	}

	env.TG.PushGroupText(g.ChatID, member, "y")
	env.Settle(t)
	fs = actionFailures(t, owner, g.ID)
	if len(fs) != 1 || fs[0].Reason != "no_delete_right" || fs[0].Count != 2 {
		t.Errorf("action failures after a second failure %+v, want one item count 2", fs)
	}
}

// ACT-6 (action-nodes).
func TestACT6_MuteUntil(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	env := testutil.StartApp(t, testutil.AppOptions{TuneActions: func(o *actions.Options) {
		o.Clock = func() time.Time { return fixed }
	}})
	const timed, forever = int64(500), int64(501)
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{timed, forever}})
	owner := env.Login(t, g.Owner)
	env.EnableBlueprint(t, owner, g.ID, "hour", bp.Chain(bp.Message,
		bp.Condition(`src.message.text == "hour"`), bp.Mute(3600)))
	env.EnableBlueprint(t, owner, g.ID, "forever", bp.Chain(bp.Message,
		bp.Condition(`src.message.text == "forever"`), bp.Mute(0)))

	env.TG.PushGroupText(g.ChatID, timed, "hour")
	env.TG.PushGroupText(g.ChatID, forever, "forever")
	env.Settle(t)

	calls := env.TG.Calls("restrictChatMember", g.ChatID)
	if len(calls) != 2 {
		t.Fatalf("restrictChatMember calls %d, want 2", len(calls))
	}
	byUser := map[string]faketg.Call{}
	for _, c := range calls {
		byUser[c.Params["user_id"]] = c
	}
	if got := byUser["500"].Params["until_date"]; got != "1893459600" {
		t.Errorf("3600 s mute until_date %q, want 1893459600 (2030-01-01T01:00:00Z)", got)
	}
	if r, _ := env.TG.Restriction(g.ChatID, forever); r.UntilDate != 0 {
		t.Errorf("permanent mute until_date %d, want 0", r.UntilDate)
	}
	if v, ok := byUser["501"].Params["until_date"]; ok {
		t.Errorf("permanent mute sends until_date=%q, want none", v)
	}
}

// ACT-7 (action-nodes; a channel identity is acted on through banChatSenderChat).
func TestACT7_ChannelSender(t *testing.T) {
	t.Parallel()
	const channel = int64(-1009999000001)
	push := func(env *testutil.AppEnv, chatID int64) {
		env.TG.PushGroupMessage(chatID, models.Message{
			From:       &models.User{ID: 136817688, IsBot: true, FirstName: "Channel", Username: "Channel_Bot"},
			SenderChat: &models.Chat{ID: channel, Type: models.ChatTypeChannel, Title: "Spam Channel"},
			Text:       "buy",
		})
	}
	settings := func(t *testing.T, c *testutil.Client, groupID int64, muteAsBan bool) {
		t.Helper()
		c.Put(t, testutil.GroupPath(groupID, "settings"), map[string]any{"delete_service_messages": []string{}, "mute_channel_as_ban": muteAsBan}).
			MustStatus(t, http.StatusOK)
	}

	t.Run("kick", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{})
		owner := env.Login(t, g.Owner)
		env.EnableBlueprint(t, owner, g.ID, "kick", bp.Chain(bp.Message, bp.Kick()))
		push(env, g.ChatID)
		env.Settle(t)
		if got, want := callCounts(env.TG, g.ChatID), map[string]int{"banChatSenderChat": 1}; !maps.Equal(got, want) {
			t.Fatalf("calls %v, want %v", got, want)
		}
		if sc := env.TG.Calls("banChatSenderChat", g.ChatID)[0].Params["sender_chat_id"]; sc != "-1009999000001" {
			t.Errorf("sender_chat_id %q, want -1009999000001", sc)
		}
		if !env.TG.SenderChatBanned(g.ChatID, channel) {
			t.Error("channel not banned in the chat")
		}
	})

	t.Run("mute setting off", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{})
		owner := env.Login(t, g.Owner)
		settings(t, owner, g.ID, false)
		env.EnableBlueprint(t, owner, g.ID, "mute", bp.Chain(bp.Message, bp.Mute(60)))
		push(env, g.ChatID)
		env.Settle(t)
		if got := callCounts(env.TG, g.ChatID); len(got) != 0 {
			t.Fatalf("calls %v, want none", got)
		}
		logs := actionLogs(t, owner, g.ID)
		if len(logs) != 1 || logs[0].Result != "failed" || deref(logs[0].Reason) != "target_unsupported" {
			t.Fatalf("action logs %+v, want one failed/target_unsupported", logs)
		}
	})

	t.Run("mute setting on", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{})
		owner := env.Login(t, g.Owner)
		settings(t, owner, g.ID, true)
		env.EnableBlueprint(t, owner, g.ID, "mute", bp.Chain(bp.Message, bp.Mute(60)))
		push(env, g.ChatID)
		env.Settle(t)
		if got, want := callCounts(env.TG, g.ChatID), map[string]int{"banChatSenderChat": 1}; !maps.Equal(got, want) {
			t.Fatalf("calls %v, want %v", got, want)
		}
		logs := actionLogs(t, owner, g.ID)
		if len(logs) != 1 || logs[0].Action != "mute" || logs[0].Result != "ok" || deref(logs[0].Effective) != "ban" {
			t.Fatalf("action logs %+v, want one mute/ok with effective ban", logs)
		}
	})
}

// ACT-8 (action-nodes; a message already deleted counts as deleted).
func TestACT8_TwoBlueprintsDeleteSameMessage(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const member = int64(500)
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{member}})
	owner := env.Login(t, g.Owner)
	env.EnableBlueprint(t, owner, g.ID, "first", bp.Chain(bp.Message, bp.Delete()))
	env.EnableBlueprint(t, owner, g.ID, "second", bp.Chain(bp.Message, bp.Delete()))

	env.TG.PushGroupText(g.ChatID, member, "x")
	env.Settle(t)

	calls := env.TG.Calls("deleteMessage", g.ChatID)
	if len(calls) != 2 || calls[0].Params["message_id"] != calls[1].Params["message_id"] {
		t.Fatalf("deleteMessage calls %+v, want 2 for the same message", calls)
	}
	logs := actionLogs(t, owner, g.ID)
	if len(logs) != 2 || logs[0].Result != "ok" || logs[1].Result != "ok" {
		t.Fatalf("action logs %+v, want 2 ok", logs)
	}
	if *logs[0].BlueprintID == *logs[1].BlueprintID {
		t.Errorf("both logs from blueprint %d, want one per blueprint", *logs[0].BlueprintID)
	}
}
