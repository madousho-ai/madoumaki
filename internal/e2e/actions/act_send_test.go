//go:build integration

package actions

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

const waitCall = 10 * time.Second

func zhLocale(c *config.Config) { c.Groups.DefaultLocale = "zh-CN" }

// ACT-9 (action-nodes; plain text with a text_mention entity, never parse_mode).
func TestACT9_SendMessageMentionsSender(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, sender, text string
		mentionLen         int
	}{
		{"chinese name", "张三", "张三 张三 的消息已删除", 2},
		{"markup in name stays as is", "<b>*x*", "<b>*x* <b>*x* 的消息已删除", 6},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := testutil.StartApp(t, testutil.AppOptions{})
			g := env.ServeGroup(t, testutil.GroupOptions{})
			owner := env.Login(t, g.Owner)
			bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message,
				bp.SendMessage("{{ evt.sender.name }} 的消息已删除", 0).Input("@mention", "evt.sender")))

			env.TG.PushGroupMessage(g.ChatID, models.Message{From: &models.User{ID: 500, FirstName: c.sender}, Text: "x"})
			env.Settle(t)

			sent := env.TG.Sent(g.ChatID)
			if len(sent) != 1 {
				t.Fatalf("sent %d messages to the group, want 1", len(sent))
			}
			m := sent[0]
			if m.Text != c.text {
				t.Errorf("text %q, want %q", m.Text, c.text)
			}
			if len(m.Entities) != 1 || m.Entities[0].Type != models.MessageEntityTypeTextMention || m.Entities[0].Offset != 0 ||
				m.Entities[0].Length != c.mentionLen || m.Entities[0].User == nil || m.Entities[0].User.ID != 500 {
				t.Errorf("entities %+v, want one text_mention of user 500 at 0, length %d", m.Entities, c.mentionLen)
			}
			if m.ParseMode != "" {
				t.Errorf("parse_mode %q, want none", m.ParseMode)
			}
			if m.LinkPreview == nil || m.LinkPreview.IsDisabled == nil || !*m.LinkPreview.IsDisabled {
				t.Errorf("link preview %+v, want disabled", m.LinkPreview)
			}
		})
	}
}

// ACT-11 (action-nodes).
func TestACT11_SendRateLimit(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	setSendPerMinute(t, env, 1)
	const member = int64(500)
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{member}})
	owner := env.Login(t, g.Owner)
	id := bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.SendMessage("注意", 0).Ref("send"))).Main
	debug(t, owner, g.ID, id)

	env.TG.PushGroupText(g.ChatID, member, "a")
	env.TG.PushGroupText(g.ChatID, member, "b")
	env.Settle(t)

	if n := len(env.TG.Calls("sendMessage", g.ChatID)); n != 1 {
		t.Fatalf("sendMessage calls %d, want 1", n)
	}
	// The two executions run at once, so either may take the one slot.
	results := map[string]int{}
	for _, l := range actionLogs(t, owner, g.ID) {
		results[l.Result+"/"+str(deref(l.Reason))]++
	}
	if want := map[string]int{"ok/<nil>": 1, "rate_limited/rate_limited": 1}; !maps.Equal(results, want) {
		t.Fatalf("action log results %v, want %v", results, want)
	}
	trs := traces(t, owner, g.ID, id)
	if len(trs) != 2 {
		t.Fatalf("traces %d, want 2", len(trs))
	}
	steps := map[string]int{}
	for _, tr := range trs {
		s := step(t, tr, "send")
		steps[tr.Outcome+"/"+s.Status+"/"+s.Action.Result]++
	}
	if want := map[string]int{"ok/ok/ok": 1, "ok/ok/rate_limited": 1}; !maps.Equal(steps, want) {
		t.Errorf("outcome/step status/action result %v, want %v", steps, want)
	}
}

func setSendPerMinute(t *testing.T, env *testutil.AppEnv, n int) {
	t.Helper()
	root := env.Root(t)
	var s map[string]any
	root.Get(t, "/api/root/blueprint-settings").MustStatus(t, http.StatusOK).JSON(t, &s)
	s["send_per_minute"] = n
	root.Put(t, "/api/root/blueprint-settings", s).MustStatus(t, http.StatusOK)
}

// ACT-12 (action-nodes).
func TestACT12_ReplyToDeletedMessage(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const member = int64(500)
	g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{member}})
	owner := env.Login(t, g.Owner)
	bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message,
		bp.Delete(), bp.SendMessage("警告", 0).Input("@reply", "evt.message")))

	env.TG.PushGroupText(g.ChatID, member, "x")
	env.Settle(t)

	if n := len(env.TG.Calls("deleteMessage", g.ChatID)); n != 1 {
		t.Fatalf("deleteMessage calls %d, want 1", n)
	}
	sent := env.TG.Sent(g.ChatID)
	if len(sent) != 1 || sent[0].Text != "警告" {
		t.Fatalf("sent %+v, want one 警告", sent)
	}
	if sent[0].ReplyParameters != nil {
		t.Errorf("reply_parameters %+v on a reply to a deleted message, want none", sent[0].ReplyParameters)
	}
}

// ACT-13 (action-nodes).
func TestACT13_DMOwner(t *testing.T) {
	t.Parallel()
	const chatID, msgID = int64(-1001234567890), 777
	const header = "来自群「测试群」的蓝图「主蓝图」\n\n可疑\n\n"
	run := func(t *testing.T, chain ...bp.Node) (*testutil.AppEnv, testutil.ServedGroup, int64, faketg.SentMessage) {
		t.Helper()
		env := testutil.StartApp(t, testutil.AppOptions{Configure: zhLocale})
		g := env.ServeGroup(t, testutil.GroupOptions{ChatID: chatID, Title: "测试群"})
		owner := env.Login(t, g.Owner)
		id := bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, chain...)).Main
		debug(t, owner, g.ID, id)
		env.TG.PushGroupMessage(g.ChatID, models.Message{ID: msgID, From: &models.User{ID: 500, FirstName: "Bob"}, Text: "x"})
		// The DM header carries the group title, and Settle renames the group for a moment.
		env.TG.WaitFor("sendMessage", 1, waitCall)
		env.Settle(t)
		dms := env.TG.Sent(g.Owner)
		if len(dms) != 1 {
			t.Fatalf("owner got %d DMs, want 1", len(dms))
		}
		return env, g, id, dms[0]
	}

	t.Run("link to the message", func(t *testing.T) {
		t.Parallel()
		_, _, _, dm := run(t, bp.DMAdmins("owner", "可疑").Input("@about", "evt.message"))
		if want := header + "https://t.me/c/1234567890/777"; dm.Text != want {
			t.Errorf("DM %q, want %q", dm.Text, want)
		}
	})
	t.Run("message deleted before", func(t *testing.T) {
		t.Parallel()
		_, _, _, dm := run(t, bp.Delete(), bp.DMAdmins("owner", "可疑").Input("@about", "evt.message"))
		if want := header + "这条消息已删除，48 小时内可在群的「最近操作」里看到"; dm.Text != want {
			t.Errorf("DM %q, want %q", dm.Text, want)
		}
	})
	t.Run("record link", func(t *testing.T) {
		t.Parallel()
		env, g, id, dm := run(t, bp.Record(), bp.DMAdmins("owner", "可疑"))
		trs := traces(t, env.Login(t, g.Owner), g.ID, id)
		if len(trs) != 1 {
			t.Fatalf("traces %d, want 1", len(trs))
		}
		want := header + "执行记录：" + env.BaseURL + "/groups/" + itoa(g.ID) + "/records/by-trace/" + trs[0].Task
		if dm.Text != want {
			t.Errorf("DM %q, want %q", dm.Text, want)
		}
	})
}

// ACT-14 (action-nodes; an admin who never started the bot does not fail the step).
func TestACT14_DMOneAdminNotStarted(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	const started, silent = int64(20), int64(21)
	g := env.ServeGroup(t, testutil.GroupOptions{Admins: []int64{started, silent}})
	env.TG.SetDMState(silent, faketg.DMNotStarted)
	owner := env.Login(t, g.Owner)
	id := bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.DMAdmins("selected", "可疑", started, silent).Ref("dm"))).Main
	debug(t, owner, g.ID, id)

	env.TG.PushGroupText(g.ChatID, 500, "x")
	env.TG.WaitFor("sendMessage", 2, waitCall)
	env.Settle(t)

	if n := len(env.TG.Sent(started)); n != 1 {
		t.Errorf("admin %d got %d DMs, want 1", started, n)
	}
	if n := len(env.TG.Sent(silent)); n != 0 {
		t.Errorf("admin %d got %d DMs, want 0", silent, n)
	}
	logs := actionLogs(t, owner, g.ID)
	if len(logs) != 2 {
		t.Fatalf("action logs %+v, want 2", logs)
	}
	byTarget := map[int64]logItem{}
	for _, l := range logs {
		if l.Action != "dm_admins" || l.Target == nil {
			t.Fatalf("log %+v, want dm_admins with a target", l)
		}
		byTarget[l.Target.ID] = l
	}
	if l := byTarget[started]; l.Result != "ok" || l.Reason != nil {
		t.Errorf("log for %d: %s/%v, want ok", started, l.Result, deref(l.Reason))
	}
	if l := byTarget[silent]; l.Result != "undelivered" || deref(l.Reason) != "not_started" {
		t.Errorf("log for %d: %s/%v, want undelivered/not_started", silent, l.Result, deref(l.Reason))
	}
	trs := traces(t, owner, g.ID, id)
	if len(trs) != 1 || trs[0].Outcome != "ok" {
		t.Fatalf("traces %+v, want one ended", trs)
	}
	if s := step(t, trs[0], "dm"); s.Status != "ok" || s.Error != nil {
		t.Errorf("dm step %s %+v, want ok", s.Status, s.Error)
	}
}

// ACT-15 (action-nodes).
func TestACT15_DMMergedWithinWindow(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{Configure: zhLocale, UseMiniredis: true})
	g := env.ServeGroup(t, testutil.GroupOptions{Title: "测试群"})
	owner := env.Login(t, g.Owner)
	bp.CommitMain(t, env, g.ID, owner.TelegramID, bp.Chain(bp.Message, bp.DMAdmins("owner", "可疑")))

	for _, text := range []string{"a", "b", "c"} {
		env.TG.PushGroupText(g.ChatID, 500, text)
	}
	env.TG.WaitFor("sendMessage", 1, waitCall)
	env.Settle(t)
	if n := len(env.TG.Sent(g.Owner)); n != 1 {
		t.Fatalf("owner got %d DMs in the window, want 1", n)
	}
	results := map[string]int{}
	for _, l := range actionLogs(t, owner, g.ID) {
		results[l.Result]++
	}
	if want := map[string]int{"ok": 1, "rate_limited": 2}; !maps.Equal(results, want) {
		t.Fatalf("action log results %v, want %v", results, want)
	}

	fastForward(env.Miniredis, time.Minute)
	env.TG.PushGroupText(g.ChatID, 500, "d")
	env.TG.WaitFor("sendMessage", 2, waitCall)
	env.Settle(t)
	dms := env.TG.Sent(g.Owner)
	if len(dms) != 2 {
		t.Fatalf("owner got %d DMs, want 2", len(dms))
	}
	if want := "来自群「测试群」的蓝图「主蓝图」\n\n可疑\n\n另有 2 条"; dms[1].Text != want {
		t.Errorf("DM after the window %q, want %q", dms[1].Text, want)
	}
}

func fastForward(m *miniredis.Miniredis, d time.Duration) { m.FastForward(d) }
