//go:build integration

package testutil

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/store"
)

const waitTimeout = 20 * time.Second

type GroupOptions struct {
	// ChatID defaults to a fresh supergroup ID.
	ChatID int64
	Title  string
	// Owner defaults to 10; Admins are plain administrators.
	Owner  int64
	Admins []int64
	// Members join the group as plain members before the bot.
	Members []int64
	// Allowlist switches the instance to allowlist mode first (if it is not) and allowlists the chat
	// before the bot joins.
	Allowlist bool
	// NotAdmin adds the main bot as a plain member instead of an administrator.
	NotAdmin bool
}

type ServedGroup struct {
	// ID is the internal group ID used in /api/groups/{id}.
	ID     int64
	ChatID int64
	Owner  int64
	Admins []int64
}

var chatSeq atomic.Int64

// NewChatID returns a supergroup chat ID no other test in the process uses.
func NewChatID() int64 { return -1001000000000 - chatSeq.Add(1) }

// ServeGroup creates a group in faketg, adds the main bot, waits until the app registered it with
// its admins, and makes it served by the instance bot: Root grants the instance bot an exception and
// the owner chooses it. Without both steps an open-mode group is not served and every "nothing
// happened" assertion passes vacuously.
func (e *AppEnv) ServeGroup(t *testing.T, o GroupOptions) ServedGroup {
	t.Helper()
	if o.ChatID == 0 {
		o.ChatID = NewChatID()
	}
	if o.Title == "" {
		o.Title = "Group " + strconv.FormatInt(-o.ChatID, 10)
	}
	if o.Owner == 0 {
		o.Owner = 10
	}
	root := e.Root(t)
	if o.Allowlist {
		var mode struct {
			Mode string `json:"mode"`
		}
		root.Get(t, "/api/root/access-mode").MustStatus(t, http.StatusOK).JSON(t, &mode)
		if mode.Mode != store.AccessModeAllowlist {
			root.Put(t, "/api/root/access-mode", map[string]any{"mode": store.AccessModeAllowlist}).MustStatus(t, http.StatusOK)
		}
		root.Post(t, "/api/root/allowlist", map[string]any{"chat_id": o.ChatID}).MustStatus(t, http.StatusCreated)
	}

	typ := models.ChatTypeSupergroup
	if o.ChatID > -1000000000000 {
		typ = models.ChatTypeGroup
	}
	e.TG.NewGroup(o.ChatID, o.Title, typ)
	e.TG.AddMemberSilently(o.ChatID, o.Owner, models.ChatMemberTypeOwner)
	for _, a := range o.Admins {
		e.TG.AddMemberSilently(o.ChatID, a, models.ChatMemberTypeAdministrator)
	}
	for _, m := range o.Members {
		e.TG.AddMemberSilently(o.ChatID, m, models.ChatMemberTypeMember)
	}
	e.TG.AddBot(o.ChatID, o.Owner)
	if !o.NotAdmin {
		e.TG.SetBotAdmin(o.ChatID, true)
	}
	g := e.WaitGroup(t, o.ChatID, func(g *store.Group) bool {
		return g.BotStatus == store.BotStatusPresent && g.AdminsSyncedAt != nil
	})

	root.Put(t, "/api/root/groups/"+strconv.FormatInt(g.ID, 10)+"/instance-bot-grant",
		map[string]any{"exception": true}).MustStatus(t, http.StatusOK)
	var sb struct {
		Serving          bool    `json:"serving"`
		NotServingReason *string `json:"not_serving_reason"`
	}
	e.Login(t, o.Owner).Put(t, GroupPath(g.ID, "service-bot"), map[string]any{"kind": "instance", "bot_id": nil}).
		MustStatus(t, http.StatusOK).JSON(t, &sb)
	if !sb.Serving {
		t.Fatalf("group %d not served after choosing the instance bot: %v", o.ChatID, deref(sb.NotServingReason))
	}
	e.Settle(t)
	return ServedGroup{ID: g.ID, ChatID: o.ChatID, Owner: o.Owner, Admins: o.Admins}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// WaitGroup waits until the group row for chatID exists and satisfies cond.
func (e *AppEnv) WaitGroup(t *testing.T, chatID int64, cond func(*store.Group) bool) *store.Group {
	t.Helper()
	var g *store.Group
	ok := Poll(waitTimeout, 10*time.Millisecond, func() bool {
		var rows []store.Group
		if err := e.DB.WithContext(context.Background()).Where("chat_id = ?", chatID).Limit(1).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			return false
		}
		g = &rows[0]
		return cond == nil || cond(g)
	})
	if !ok {
		t.Fatalf("group %d: wanted state not reached in %v; last row %s", chatID, waitTimeout, fmtGroup(g))
	}
	return g
}

func fmtGroup(g *store.Group) string {
	if g == nil {
		return "<none>"
	}
	return fmt.Sprintf("{id:%d bot_status:%s admins_synced:%v}", g.ID, g.BotStatus, g.AdminsSyncedAt != nil)
}
