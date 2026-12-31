//go:build integration

package servicebot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

const wait = 10 * time.Second

const e2eTick = time.Millisecond

// userBot is a bot registered in faketg that a test can hand to the app as a user bot.
type userBot struct {
	ID       int64
	Token    string
	Username string
}

// newUserBot registers bot id in faketg; it is not yet known to the app.
func newUserBot(env *testutil.AppEnv, id int64) userBot {
	b := userBot{ID: id, Token: botToken(id), Username: fmt.Sprintf("svc%d_bot", id)}
	env.TG.RegisterBot(faketg.BotSpec{Token: b.Token, ID: b.ID, Username: b.Username, FirstName: "Svc " + b.Username})
	return b
}

func botToken(id int64) string {
	return fmt.Sprintf("%d:AAsvc%s", id, strings.Repeat("x", 31))
}

// forwardFrom pushes a private message that from forwarded from origin, with the client language
// lang. faketg's PushForward has no language, and the registration reply follows the sender's
// language, so this goes through PushGroupMessage with a private chat (no group, no fanout).
func forwardFrom(env *testutil.AppEnv, from int64, lang string, origin *models.MessageOrigin, text string) {
	env.TG.PushGroupMessage(from, models.Message{
		Chat:          models.Chat{ID: from, Type: models.ChatTypePrivate},
		From:          &models.User{ID: from, FirstName: fmt.Sprintf("u%d", from), LanguageCode: lang},
		Text:          text,
		ForwardOrigin: origin,
	})
}

func botFatherOrigin() *models.MessageOrigin {
	return &models.MessageOrigin{Type: models.MessageOriginTypeUser, MessageOriginUser: &models.MessageOriginUser{
		Type: models.MessageOriginTypeUser, Date: int(time.Now().Unix()),
		SenderUser: models.User{ID: faketg.BotFatherID, IsBot: true, FirstName: "BotFather", Username: "BotFather"},
	}}
}

// forwardToken forwards BotFather's new-bot message for b from `from`, in Chinese.
func forwardToken(env *testutil.AppEnv, from int64, b userBot) {
	forwardFrom(env, from, "zh-hans", botFatherOrigin(), faketg.BotFatherNewBotText(b.Username, b.Token))
}

// waitReply waits for the main bot's n-th private message to chat and returns its text.
func waitReply(t *testing.T, env *testutil.AppEnv, chat int64, n int) string {
	t.Helper()
	var sent []faketg.SentMessage
	if !testutil.Poll(wait, 5*time.Millisecond, func() bool {
		sent = env.TG.Sent(chat)
		return len(sent) >= n
	}) {
		t.Fatalf("main bot sent %d private messages to %d, want %d: %+v", len(sent), chat, n, sent)
	}
	return sent[n-1].Text
}

// register logs owner in (so the account exists), forwards b's token and checks the reply says it
// was registered.
func register(t *testing.T, env *testutil.AppEnv, owner int64, b userBot) {
	t.Helper()
	env.Login(t, owner)
	n := len(env.TG.Sent(owner))
	forwardToken(env, owner, b)
	if got, want := waitReply(t, env, owner, n+1), "✅ 已登记 @"+b.Username+"。建议删掉刚才那条转发消息。"; got != want {
		t.Fatalf("registration reply %q, want %q", got, want)
	}
}

// joinGroup adds b to the group as an administrator, notifying it, and waits until the app saw it
// there and (for a registrant who is a group admin) opened the grant.
func joinGroup(t *testing.T, env *testutil.AppEnv, b userBot, chatID, by int64) {
	t.Helper()
	env.TG.SetBotStatusFor(b.Token, chatID, by, models.ChatMemberTypeAdministrator, true)
	waitBotChat(t, env, b.ID, chatID, store.BotStatusPresent)
}

func waitBotChat(t *testing.T, env *testutil.AppEnv, botID, chatID int64, status string) {
	t.Helper()
	var rows []store.UserBotChat
	if !testutil.Poll(wait, 5*time.Millisecond, func() bool {
		rows = nil
		if err := env.DB.Where("bot_id = ? AND chat_id = ?", botID, chatID).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		return len(rows) == 1 && rows[0].Status == status
	}) {
		t.Fatalf("user_bot_chats for bot %d in %d: %+v, want status %s", botID, chatID, rows, status)
	}
}

func grantOf(t *testing.T, env *testutil.AppEnv, botID, groupID int64) *store.UserBotGrant {
	t.Helper()
	var rows []store.UserBotGrant
	if err := env.DB.Where("bot_id = ? AND group_id = ?", botID, groupID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

func waitGrant(t *testing.T, env *testutil.AppEnv, botID, groupID int64, allowed bool) {
	t.Helper()
	if !testutil.Poll(wait, 5*time.Millisecond, func() bool {
		g := grantOf(t, env, botID, groupID)
		return g != nil && g.Allowed == allowed
	}) {
		t.Fatalf("grant of bot %d in group %d: %+v, want allowed=%v", botID, groupID, grantOf(t, env, botID, groupID), allowed)
	}
}

type serviceBot struct {
	Current *struct {
		Kind  string `json:"kind"`
		BotID *int64 `json:"bot_id"`
	} `json:"current"`
	Implicit         bool    `json:"implicit"`
	Serving          bool    `json:"serving"`
	NotServingReason *string `json:"not_serving_reason"`
	UnboundReason    *string `json:"unbound_reason"`
	Candidates       []struct {
		Kind       string  `json:"kind"`
		BotID      *int64  `json:"bot_id"`
		Selectable bool    `json:"selectable"`
		Why        *string `json:"why"`
	} `json:"candidates"`
}

func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// chooseUser selects b as the group's service bot, as c, and requires 200 with serving=true.
func chooseUser(t *testing.T, c *testutil.Client, groupID int64, b userBot) serviceBot {
	t.Helper()
	sb := testutil.Do[serviceBot](t, c, http.MethodPut, testutil.GroupPath(groupID, "service-bot"),
		map[string]any{"kind": "user", "bot_id": b.ID}, http.StatusOK)
	if !sb.Serving || sb.NotServingReason != nil {
		t.Fatalf("after choosing bot %d: serving=%v not_serving_reason=%s, want true/<nil>", b.ID, sb.Serving, str(sb.NotServingReason))
	}
	return sb
}

func getServiceBot(t *testing.T, c *testutil.Client, groupID int64) serviceBot {
	t.Helper()
	return testutil.Do[serviceBot](t, c, http.MethodGet, testutil.GroupPath(groupID, "service-bot"), nil, http.StatusOK)
}

// servedByUserBot is the usual SVC precondition: a group served by the instance bot, a user bot of
// the group owner registered and present as an administrator, then chosen as the service bot.
type servedByUserBot struct {
	G     testutil.ServedGroup
	X     userBot
	Owner *testutil.Client
}

func serveWithUserBot(t *testing.T, env *testutil.AppEnv, xID int64, o testutil.GroupOptions) servedByUserBot {
	t.Helper()
	g := env.ServeGroup(t, o)
	x := newUserBot(env, xID)
	register(t, env, g.Owner, x)
	joinGroup(t, env, x, g.ChatID, g.Owner)
	waitGrant(t, env, x.ID, g.ID, true)
	owner := env.Login(t, g.Owner)
	chooseUser(t, owner, g.ID, x)
	return servedByUserBot{G: g, X: x, Owner: owner}
}

func countUserBots(t *testing.T, env *testutil.AppEnv) int64 {
	t.Helper()
	var n int64
	if err := env.DB.Model(&store.UserBot{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func recordsOf(t *testing.T, env *testutil.AppEnv, groupID int64) []store.ExecutionRecord {
	t.Helper()
	var rs []store.ExecutionRecord
	if err := env.DB.Where("group_id = ?", groupID).Order("id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	return rs
}

func actionLogs(t *testing.T, env *testutil.AppEnv, groupID int64) []store.ActionLog {
	t.Helper()
	var rs []store.ActionLog
	if err := env.DB.Where("group_id = ?", groupID).Order("id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	return rs
}

// recordedAt lists the record nodes, as blueprint/node, the execution behind r went through.
func recordedAt(t *testing.T, r store.ExecutionRecord) string {
	t.Helper()
	var tr records.Trace
	if err := json.Unmarshal([]byte(r.Trace), &tr); err != nil {
		t.Fatalf("record %d trace: %v", r.ID, err)
	}
	parts := make([]string, len(tr.Recorded))
	for i, at := range tr.Recorded {
		parts[i] = at.Blueprint + "/" + at.Node
	}
	return strings.Join(parts, ",")
}

// brief renders records as commit:recorded-at:event:bot for failure messages.
func brief(rs []store.ExecutionRecord) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		var tr records.Trace
		_ = json.Unmarshal([]byte(r.Trace), &tr)
		at := make([]string, len(tr.Recorded))
		for j, a := range tr.Recorded {
			at[j] = a.Blueprint + "/" + a.Node
		}
		parts[i] = fmt.Sprintf("c%d:%s:%s:bot%d", r.CommitID, strings.Join(at, ","), r.Event, i64(r.BotID))
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func i64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// mainCallsIn returns the main bot's calls whose chat_id is chatID, of any method.
func mainCallsIn(env *testutil.AppEnv, chatID int64, methods ...string) []faketg.Call {
	var out []faketg.Call
	for _, m := range methods {
		out = append(out, env.TG.CallsFor(faketg.Token, m, chatID)...)
	}
	return out
}

var actionMethods = []string{"deleteMessage", "sendMessage", "banChatMember", "unbanChatMember", "restrictChatMember",
	"banChatSenderChat", "approveChatJoinRequest", "declineChatJoinRequest"}

// presentGroup is ServeGroup without the last two steps: the main bot is an administrator and the
// app synced the admins, but no service bot is chosen (open mode: none_selected).
func presentGroup(t *testing.T, env *testutil.AppEnv, owner int64, admins, members []int64) testutil.ServedGroup {
	t.Helper()
	chatID := testutil.NewChatID()
	env.TG.NewGroup(chatID, fmt.Sprintf("Group %d", -chatID), models.ChatTypeSupergroup)
	env.TG.AddMemberSilently(chatID, owner, models.ChatMemberTypeOwner)
	for _, a := range admins {
		env.TG.AddMemberSilently(chatID, a, models.ChatMemberTypeAdministrator)
	}
	for _, m := range members {
		env.TG.AddMemberSilently(chatID, m, models.ChatMemberTypeMember)
	}
	env.TG.AddBot(chatID, owner)
	env.TG.SetBotAdmin(chatID, true)
	g := env.WaitGroup(t, chatID, func(g *store.Group) bool {
		return g.BotStatus == store.BotStatusPresent && g.AdminsSyncedAt != nil
	})
	return testutil.ServedGroup{ID: g.ID, ChatID: chatID, Owner: owner, Admins: admins}
}

func ctx() context.Context { return context.Background() }

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
