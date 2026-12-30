//go:build integration

package actions

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// ACT-16 (action-nodes).
func TestACT16_JoinRequests(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*testutil.AppEnv, testutil.ServedGroup, *testutil.Client, int64) {
		t.Helper()
		env := testutil.StartApp(t, testutil.AppOptions{})
		g := env.ServeGroup(t, testutil.GroupOptions{})
		owner := env.Login(t, g.Owner)
		id := env.EnableBlueprint(t, owner, g.ID, "requests", bp.Chain(bp.JoinRequest,
			bp.Condition(`src.applicant.bio == ""`).Else(bp.Approve()),
			bp.Decline()))
		return env, g, owner, id
	}
	applicant := func(id int64) models.User { return models.User{ID: id, FirstName: "Applicant"} }

	t.Run("empty bio declined, bio approved", func(t *testing.T) {
		t.Parallel()
		env, g, _, _ := setup(t)
		env.TG.PushJoinRequest(g.ChatID, applicant(600), "", nil, 0)
		env.TG.PushJoinRequest(g.ChatID, applicant(601), "I like cats", nil, 0)
		env.Settle(t)
		if got, want := callCounts(env.TG, g.ChatID), map[string]int{"declineChatJoinRequest": 1, "approveChatJoinRequest": 1}; !maps.Equal(got, want) {
			t.Fatalf("calls %v, want %v", got, want)
		}
		if uid := env.TG.Calls("declineChatJoinRequest", g.ChatID)[0].Params["user_id"]; uid != "600" {
			t.Errorf("declined user %s, want 600", uid)
		}
		if uid := env.TG.Calls("approveChatJoinRequest", g.ChatID)[0].Params["user_id"]; uid != "601" {
			t.Errorf("approved user %s, want 601", uid)
		}
	})
	t.Run("disabled blueprint", func(t *testing.T) {
		t.Parallel()
		env, g, owner, id := setup(t)
		owner.Patch(t, bpPath(g.ID, id), map[string]any{"enabled": false}).MustStatus(t, http.StatusOK)
		env.TG.PushJoinRequest(g.ChatID, applicant(600), "", nil, 0)
		env.TG.PushJoinRequest(g.ChatID, applicant(601), "I like cats", nil, 0)
		env.Settle(t)
		if got := callCounts(env.TG, g.ChatID); len(got) != 0 {
			t.Fatalf("calls %v with the blueprint disabled, want none", got)
		}
	})
	t.Run("same request twice", func(t *testing.T) {
		t.Parallel()
		env, g, _, _ := setup(t)
		date := int(time.Now().Unix())
		env.TG.PushJoinRequest(g.ChatID, applicant(600), "", nil, date)
		env.TG.PushJoinRequest(g.ChatID, applicant(600), "", nil, date)
		env.Settle(t)
		if got, want := callCounts(env.TG, g.ChatID), map[string]int{"declineChatJoinRequest": 1}; !maps.Equal(got, want) {
			t.Fatalf("calls %v, want %v", got, want)
		}
	})
}

// ACT-17 (action-nodes; the sender's bio is fetched only when a node reads it).
func TestACT17_BioOnDemand(t *testing.T) {
	t.Parallel()
	const sender = int64(500)
	cases := []struct {
		name     string
		profile  bool
		expr     string
		getChats int
		deletes  int
	}{
		{"a node reads the sender but not bio", true, `src.sender.name == "u500"`, 0, 1},
		{"a node reads bio", true, `src.sender.bio == ""`, 1, 0},
		{"sender profile off", false, `src.sender.bio == ""`, 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := testutil.StartApp(t, testutil.AppOptions{})
			g := env.ServeGroup(t, testutil.GroupOptions{Members: []int64{sender}})
			env.TG.SetUserBio(sender, "buy followers")
			owner := env.Login(t, g.Owner)
			src := bp.Source(bp.Message).Set("sender_profile", c.profile)
			env.EnableBlueprint(t, owner, g.ID, "bio", bp.ChainFrom(src, bp.Condition(c.expr), bp.Delete()))

			env.TG.PushGroupText(g.ChatID, sender, "hi")
			env.Settle(t)

			if n := len(env.TG.Calls("getChat", sender)); n != c.getChats {
				t.Errorf("getChat of the sender %d, want %d", n, c.getChats)
			}
			if n := len(env.TG.Calls("deleteMessage", g.ChatID)); n != c.deletes {
				t.Errorf("deleteMessage calls %d, want %d", n, c.deletes)
			}
		})
	}
}

func setServiceDeletes(t *testing.T, c *testutil.Client, groupID int64, kinds ...string) {
	t.Helper()
	c.Put(t, testutil.GroupPath(groupID, "settings"), map[string]any{"delete_service_messages": kinds, "mute_channel_as_ban": false}).
		MustStatus(t, http.StatusOK)
}

// ACT-18 (action-nodes).
func TestACT18_DeleteServiceMessages(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{})
	owner := env.Login(t, g.Owner)
	setServiceDeletes(t, owner, g.ID, faketg.ServiceJoin)

	join := env.TG.PushServiceMessage(g.ChatID, faketg.ServiceJoin, 500)
	env.TG.PushServiceMessage(g.ChatID, faketg.ServicePin, g.Owner)
	env.Settle(t)

	dels := env.TG.Calls("deleteMessage", g.ChatID)
	if len(dels) != 1 || dels[0].Params["message_id"] != itoa(int64(join)) {
		t.Fatalf("deleteMessage calls %+v, want one of the join message %d", dels, join)
	}
	logs := actionLogs(t, owner, g.ID)
	if len(logs) != 1 {
		t.Fatalf("action logs %+v, want 1", logs)
	}
	l := logs[0]
	if l.Source != "group_setting" || l.Action != "delete_service_message" || deref(l.ServiceKind) != "join" || l.Result != "ok" || l.BlueprintID != nil {
		t.Errorf("log %s/%s/%v/%s blueprint %v, want group_setting/delete_service_message/join/ok without a blueprint",
			l.Source, l.Action, deref(l.ServiceKind), l.Result, deref(l.BlueprintID))
	}
}

// ACT-19 (action-nodes; service message deletes have their own queue, so they do not hold back
// blueprint tasks).
func TestACT19_ManyJoinsThenMessage(t *testing.T) {
	t.Parallel()
	env := testutil.StartApp(t, testutil.AppOptions{})
	g := env.ServeGroup(t, testutil.GroupOptions{})
	owner := env.Login(t, g.Owner)
	setServiceDeletes(t, owner, g.ID, faketg.ServiceJoin)
	env.EnableBlueprint(t, owner, g.ID, "notice", bp.Chain(bp.Message,
		bp.Condition(`src.message.text == "hello"`), bp.SendMessage("收到", 0)))

	joins := map[string]bool{}
	for i := range 100 {
		joins[itoa(int64(env.TG.PushServiceMessage(g.ChatID, faketg.ServiceJoin, 1000+int64(i))))] = true
	}
	env.TG.PushGroupText(g.ChatID, 500, "hello")
	env.Settle(t)

	deleted := map[string]bool{}
	for _, c := range env.TG.Calls("deleteMessage", g.ChatID) {
		deleted[c.Params["message_id"]] = true
	}
	if !maps.Equal(deleted, joins) {
		t.Errorf("deleted %d distinct messages, want exactly the 100 join messages", len(deleted))
	}
	if n := len(env.TG.Calls("deleteMessage", g.ChatID)); n != 100 {
		t.Errorf("deleteMessage calls %d, want 100", n)
	}
	sent := env.TG.Sent(g.ChatID)
	if len(sent) != 1 || sent[0].Text != "收到" {
		t.Errorf("sent %+v, want one 收到", sent)
	}
	var page struct {
		Total int64 `json:"total"`
	}
	owner.Get(t, testutil.GroupPath(g.ID, "action-logs")+"?action=delete_service_message&result=ok").MustStatus(t, http.StatusOK).JSON(t, &page)
	if page.Total != 100 {
		t.Errorf("ok delete_service_message logs %d, want 100", page.Total)
	}
}
