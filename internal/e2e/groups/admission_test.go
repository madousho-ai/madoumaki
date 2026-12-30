//go:build integration

package groups_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// GRP-12 (P1, 双库)
func TestGRP12_SwitchToAllowlistKeepsCurrentGroups(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	a := env.ServeGroup(t, testutil.GroupOptions{Owner: 10})
	b := env.ServeGroup(t, testutil.GroupOptions{Owner: 20})
	const gone = int64(-1002000012003)
	newGroup(env, gone, "Gone", 30)
	env.TG.AddBot(gone, 30)
	env.WaitGroup(t, gone, func(g *store.Group) bool { return g.AdminsSyncedAt != nil })
	env.TG.KickBot(gone, 30)
	env.WaitGroup(t, gone, func(g *store.Group) bool { return g.BotStatus == store.BotStatusLeft })
	root := env.Root(t)

	preview := testutil.Do[struct {
		AddedToAllowlist int64 `json:"added_to_allowlist"`
	}](t, root, http.MethodGet, "/api/root/access-mode/preview?mode=allowlist", nil, http.StatusOK)
	if preview.AddedToAllowlist != 2 {
		t.Fatalf("preview added_to_allowlist = %d, want 2", preview.AddedToAllowlist)
	}

	type setMode struct {
		Mode             string `json:"mode"`
		AddedToAllowlist int    `json:"added_to_allowlist"`
	}
	got := testutil.Do[setMode](t, root, http.MethodPut, "/api/root/access-mode", map[string]any{"mode": "allowlist"}, http.StatusOK)
	if got != (setMode{"allowlist", 2}) {
		t.Fatalf("switch = %+v, want allowlist with 2 added", got)
	}
	al := allowlist(t, env)
	chats := []int64{}
	for _, it := range al {
		if it.Source != "mode_switch" || it.CreatedBy.TelegramID != testutil.RootID {
			t.Fatalf("allowlist item = %+v, want source mode_switch by Root", it)
		}
		chats = append(chats, it.ChatID)
	}
	slices.Sort(chats)
	if want := []int64{b.ChatID, a.ChatID}; !slices.Equal(chats, want) {
		t.Fatalf("allowlisted chats = %v, want %v", chats, want)
	}

	env.Settle(t)
	if n := len(env.TG.Calls("leaveChat")); n != 0 {
		t.Fatalf("leaveChat calls = %d, want 0", n)
	}
	for _, g := range []testutil.ServedGroup{a, b} {
		if body := testutil.Do[groupBody](t, env.Login(t, g.Owner), http.MethodGet, path(g.ID), nil, http.StatusOK); !body.Serving {
			t.Fatalf("group %d after the switch = %+v, want serving", g.ChatID, body)
		}
	}
	again := testutil.Do[setMode](t, root, http.MethodPut, "/api/root/access-mode", map[string]any{"mode": "allowlist"}, http.StatusOK)
	if again != (setMode{"allowlist", 0}) {
		t.Fatalf("switching again = %+v, want nothing added", again)
	}
}

// joinBlocked has owner add the bot to a group that is not on the allowlist and waits until the
// bot left it for the n-th time.
func joinBlocked(t *testing.T, env *testutil.AppEnv, chat, by int64, n int) {
	t.Helper()
	env.TG.AddBot(chat, by)
	waitCalls(t, env, "leaveChat", chat, n)
	env.Settle(t)
}

// GRP-13 (P1)
func TestGRP13_BlockedJoinMakesAdmissionRequest(t *testing.T) {
	t.Parallel()
	t.Run("with notice", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		setMode(t, env, "allowlist")
		const chat = int64(-1002000013001)
		newGroup(env, chat, "Outsiders", 10)
		env.TG.AddMemberSilently(chat, 11, models.ChatMemberTypeAdministrator)

		joinBlocked(t, env, chat, 10, 1)
		req := requests(t, env, "pending")
		if len(req) != 1 || req[0].ChatID != chat || req[0].Title != "Outsiders" || req[0].Count != 1 || req[0].Status != "pending" ||
			req[0].AddedBy == nil || *req[0].AddedBy != (addedBy{10, "u10"}) {
			t.Fatalf("admission requests = %+v", req)
		}
		sent, left := calls(env, "sendMessage", chat), calls(env, "leaveChat", chat)
		if len(sent) != 1 || sent[0].Params["text"] != leaveNotice || len(left) != 1 || left[0].At.Before(sent[0].At) {
			t.Fatalf("sendMessage %v, leaveChat %v: want the notice first, then one leave", sent, left)
		}
		if l := rootGroups(t, env); len(l) != 0 {
			t.Fatalf("a blocked group got registered: %+v", l)
		}

		joinBlocked(t, env, chat, 11, 2)
		req = requests(t, env, "pending")
		if len(req) != 1 || req[0].Count != 2 || req[0].AddedBy == nil || *req[0].AddedBy != (addedBy{11, "u11"}) {
			t.Fatalf("admission requests after the second join = %+v", req)
		}
		if n := len(calls(env, "sendMessage", chat)); n != 2 {
			t.Fatalf("sendMessage calls = %d, want one notice per join", n)
		}
	})
	t.Run("leave_notice off", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{Configure: func(c *config.Config) { c.Groups.LeaveNotice = false }})
		setMode(t, env, "allowlist")
		const chat = int64(-1002000013002)
		newGroup(env, chat, "Quiet outsiders", 10)
		joinBlocked(t, env, chat, 10, 1)
		if n := len(calls(env, "sendMessage", chat)); n != 0 {
			t.Fatalf("sendMessage calls = %d, want 0 with leave_notice off", n)
		}
		if req := requests(t, env, "pending"); len(req) != 1 || req[0].Count != 1 {
			t.Fatalf("admission requests = %+v", req)
		}
	})
}

// GRP-14 (P2)
func TestGRP14_ApproveRejectAndAllowlist(t *testing.T) {
	t.Parallel()
	t.Run("approve", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		setMode(t, env, "allowlist")
		const chat = int64(-1002000014001)
		newGroup(env, chat, "Applicant", 10)
		joinBlocked(t, env, chat, 10, 1)

		it := testutil.Do[allowlistItem](t, env.Root(t), http.MethodPost, "/api/root/admission-requests/"+itoa(chat)+"/approve", nil, http.StatusOK)
		if it.ChatID != chat || it.Source != "approved" || it.CreatedBy.TelegramID != testutil.RootID {
			t.Fatalf("approved entry = %+v", it)
		}
		if req := requests(t, env, "pending"); len(req) != 0 {
			t.Fatalf("pending requests after approval = %+v", req)
		}
		env.TG.AddBot(chat, 10)
		env.WaitGroup(t, chat, func(g *store.Group) bool { return g.BotStatus == store.BotStatusPresent && g.AdminsSyncedAt != nil })
		env.Settle(t)
		if n := len(calls(env, "leaveChat", chat)); n != 1 {
			t.Fatalf("leaveChat calls = %d, want only the one before approval", n)
		}
	})
	t.Run("reject", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		setMode(t, env, "allowlist")
		const chat = int64(-1002000014002)
		newGroup(env, chat, "Spam", 10)
		joinBlocked(t, env, chat, 10, 1)
		root := env.Root(t)
		root.Post(t, "/api/root/admission-requests/"+itoa(chat)+"/reject", nil).MustStatus(t, http.StatusNoContent)
		if req := requests(t, env, "rejected"); len(req) != 1 || req[0].ChatID != chat || req[0].Status != "rejected" {
			t.Fatalf("rejected requests = %+v", req)
		}
		root.Post(t, "/api/root/admission-requests/"+itoa(chat)+"/approve", nil).MustStatus(t, http.StatusConflict)
		if al := allowlist(t, env); len(al) != 0 {
			t.Fatalf("allowlist = %+v, want empty", al)
		}
	})
	t.Run("by chat ID", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		root := env.Root(t)
		const chat = int64(-1002000014003)
		it := testutil.Do[allowlistItem](t, root, http.MethodPost, "/api/root/allowlist", map[string]any{"chat_id": chat}, http.StatusCreated)
		if it.ChatID != chat || it.Source != "manual" {
			t.Fatalf("added entry = %+v", it)
		}
		root.Post(t, "/api/root/allowlist", map[string]any{"chat_id": chat}).MustStatus(t, http.StatusConflict)
		root.Delete(t, "/api/root/allowlist/"+itoa(chat)).MustStatus(t, http.StatusNoContent)
		if al := allowlist(t, env); len(al) != 0 {
			t.Fatalf("allowlist after removal = %+v", al)
		}
	})
	t.Run("remove in allowlist mode leaves", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{Allowlist: true})
		env.Root(t).Delete(t, "/api/root/allowlist/"+itoa(g.ChatID)).MustStatus(t, http.StatusNoContent)
		waitCalls(t, env, "leaveChat", g.ChatID, 1)
		env.WaitGroup(t, g.ChatID, func(r *store.Group) bool { return r.BotStatus == store.BotStatusLeft })
		env.Settle(t)
		if n := len(calls(env, "leaveChat", g.ChatID)); n != 1 {
			t.Fatalf("leaveChat calls = %d, want 1", n)
		}
	})
	t.Run("remove in open mode stays", func(t *testing.T) {
		t.Parallel()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{})
		root := env.Root(t)
		root.Post(t, "/api/root/allowlist", map[string]any{"chat_id": g.ChatID}).MustStatus(t, http.StatusCreated)
		root.Delete(t, "/api/root/allowlist/"+itoa(g.ChatID)).MustStatus(t, http.StatusNoContent)
		env.Settle(t)
		if n := len(env.TG.Calls("leaveChat")); n != 0 {
			t.Fatalf("leaveChat calls = %d, want 0 in open mode", n)
		}
	})
}

// GRP-15 (P2, 65c2824)
func TestGRP15_LeaveRetryAfterBackoff(t *testing.T) {
	t.Parallel()
	// FastForward is what lets the 5s leave backoff pass without waiting for it.
	env := testutil.StartApp(t, testutil.AppOptions{UseMiniredis: true})
	setMode(t, env, "allowlist")
	const chat = int64(-1002000015001)
	newGroup(env, chat, "Sticky", 10)
	env.TG.FailNext("leaveChat", chat, 1, http.StatusInternalServerError, 0)
	joinBlocked(t, env, chat, 10, 1)
	if g, _ := env.TG.Group(chat); g.Bot.Status != models.ChatMemberTypeMember {
		t.Fatalf("bot status in the group = %s, want still a member after the failed leave", g.Bot.Status)
	}

	env.TG.PushGroupText(chat, 10, "during backoff")
	env.Settle(t)
	if n := len(calls(env, "leaveChat", chat)); n != 1 {
		t.Fatalf("leaveChat calls during backoff = %d, want 1", n)
	}

	env.Miniredis.FastForward(6 * time.Second)
	env.TG.PushGroupText(chat, 10, "after backoff")
	waitCalls(t, env, "leaveChat", chat, 2)
	env.Settle(t)
	if n := len(calls(env, "leaveChat", chat)); n != 2 {
		t.Fatalf("leaveChat calls = %d, want 2", n)
	}
	if n := len(calls(env, "sendMessage", chat)); n != 1 {
		t.Fatalf("sendMessage calls = %d, want the single notice of the first leave", n)
	}
	if req := requests(t, env, "pending"); len(req) != 1 || req[0].Count != 1 {
		t.Fatalf("admission requests = %+v, want count still 1", req)
	}
	if g, _ := env.TG.Group(chat); g.Bot.Status != models.ChatMemberTypeLeft {
		t.Fatalf("bot status in the group = %s, want left", g.Bot.Status)
	}
}
