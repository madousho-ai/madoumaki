//go:build integration

package groups_test

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/groups"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/telegram"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

const (
	waitTimeout  = 10 * time.Second
	adminRefresh = 5 * time.Minute
	leaveNotice  = "This group is not on the bot's group allowlist, so the bot is leaving. Contact the instance Root to request access."
)

type addedBy struct {
	TelegramID  int64  `json:"telegram_id"`
	DisplayName string `json:"display_name"`
}

type rootGroup struct {
	ID        int64      `json:"id"`
	ChatID    int64      `json:"chat_id"`
	Title     string     `json:"title"`
	Type      string     `json:"type"`
	BotStatus string     `json:"bot_status"`
	Serving   bool       `json:"serving"`
	AddedBy   *addedBy   `json:"added_by"`
	LeftAt    *time.Time `json:"left_at"`
}

func rootGroups(t *testing.T, env *testutil.AppEnv) []rootGroup {
	t.Helper()
	page := testutil.Do[struct {
		Items []rootGroup `json:"items"`
	}](t, env.Root(t), http.MethodGet, "/api/root/groups", nil, http.StatusOK)
	return page.Items
}

type myGroup struct {
	ID        int64      `json:"id"`
	ChatID    int64      `json:"chat_id"`
	AdminType string     `json:"admin_type"`
	Serving   bool       `json:"serving"`
	BotStatus string     `json:"bot_status"`
	LeftAt    *time.Time `json:"left_at"`
}

func myGroups(t *testing.T, c *testutil.Client) []myGroup {
	t.Helper()
	return testutil.Do[struct {
		Items []myGroup `json:"items"`
	}](t, c, http.MethodGet, "/api/groups", nil, http.StatusOK).Items
}

type groupBody struct {
	ID               int64   `json:"id"`
	ChatID           int64   `json:"chat_id"`
	BotStatus        string  `json:"bot_status"`
	Serving          bool    `json:"serving"`
	NotServingReason *string `json:"not_serving_reason"`
	AdminsStale      bool    `json:"admins_stale"`
	AdminType        *string `json:"admin_type"`
}

type admissionRequest struct {
	ChatID  int64    `json:"chat_id"`
	Title   string   `json:"title"`
	AddedBy *addedBy `json:"added_by"`
	Count   int      `json:"count"`
	Status  string   `json:"status"`
}

func requests(t *testing.T, env *testutil.AppEnv, status string) []admissionRequest {
	t.Helper()
	return testutil.Do[struct {
		Items []admissionRequest `json:"items"`
	}](t, env.Root(t), http.MethodGet, "/api/root/admission-requests?status="+status, nil, http.StatusOK).Items
}

type allowlistItem struct {
	ChatID    int64  `json:"chat_id"`
	Source    string `json:"source"`
	CreatedBy struct {
		TelegramID int64 `json:"telegram_id"`
	} `json:"created_by"`
}

func allowlist(t *testing.T, env *testutil.AppEnv) []allowlistItem {
	t.Helper()
	return testutil.Do[struct {
		Items []allowlistItem `json:"items"`
	}](t, env.Root(t), http.MethodGet, "/api/root/allowlist", nil, http.StatusOK).Items
}

func setMode(t *testing.T, env *testutil.AppEnv, mode string) {
	t.Helper()
	env.Root(t).Put(t, "/api/root/access-mode", map[string]any{"mode": mode}).MustStatus(t, http.StatusOK)
}

// newGroup creates a supergroup in faketg with an owner, but does not add the bot.
func newGroup(env *testutil.AppEnv, chatID int64, title string, owner int64) {
	typ := models.ChatTypeSupergroup
	if chatID > -1000000000000 {
		typ = models.ChatTypeGroup
	}
	env.TG.NewGroup(chatID, title, typ)
	env.TG.AddMemberSilently(chatID, owner, models.ChatMemberTypeOwner)
}

func calls(env *testutil.AppEnv, method string, chatID int64) []faketg.Call {
	return env.TG.Calls(method, chatID)
}

// waitCalls waits until chatID got n calls of method.
func waitCalls(t *testing.T, env *testutil.AppEnv, method string, chatID int64, n int) []faketg.Call {
	t.Helper()
	ok := testutil.Poll(waitTimeout, 5*time.Millisecond, func() bool { return len(calls(env, method, chatID)) >= n })
	got := calls(env, method, chatID)
	if !ok {
		t.Fatalf("chat %d got %d %s calls, want %d", chatID, len(got), method, n)
	}
	return got
}

func countGroups(t *testing.T, env *testutil.AppEnv) int64 {
	t.Helper()
	var n int64
	if err := env.DB.Model(&store.Group{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func path(id int64) string { return testutil.GroupPath(id) }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// holdTG wraps the groups service's Telegram client so a test can keep getChatAdministrators for one
// chat waiting; faketg answers at once and has no such switch.
type holdTG struct {
	groups.Telegram

	mu      sync.Mutex
	chatID  int64
	release chan struct{}
	entered chan struct{}
}

func (h *holdTG) Hold(chatID int64, entered int) (release func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.chatID, h.release, h.entered = chatID, make(chan struct{}), make(chan struct{}, entered)
	var once sync.Once
	rel := h.release
	return func() { once.Do(func() { close(rel) }) }
}

func (h *holdTG) GetChatAdministrators(ctx context.Context, chatID int64) ([]telegram.ChatMember, error) {
	h.mu.Lock()
	rel, entered := h.release, h.entered
	held := rel != nil && chatID == h.chatID
	h.mu.Unlock()
	if held {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-rel:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return h.Telegram.GetChatAdministrators(ctx, chatID)
}
