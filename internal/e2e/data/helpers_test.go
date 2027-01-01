//go:build integration

package data_test

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

const recordWait = 10 * time.Second

type env struct {
	*testutil.AppEnv

	G     testutil.ServedGroup
	Owner *testutil.Client
}

func start(t *testing.T, o testutil.AppOptions, g testutil.GroupOptions) *env {
	t.Helper()
	if o.Clock == nil {
		o.Clock = testutil.NewClock()
	}
	a := testutil.StartApp(t, o)
	sg := a.ServeGroup(t, g)
	return &env{AppEnv: a, G: sg, Owner: a.Login(t, sg.Owner)}
}

func chainRecord() blueprint.Graph { return bp.Chain(bp.Message, bp.Record()) }

// send pushes a text from a member and waits until the group has want records.
func (e *env) send(t *testing.T, from int64, text string, want int) {
	t.Helper()
	e.TG.PushGroupText(e.G.ChatID, from, text)
	e.WaitRecords(t, e.G.ID, want, recordWait)
}

// count is the number of rows of model's table that belong to the group.
func (e *env) count(t *testing.T, model any, groupID int64) int64 {
	t.Helper()
	var n int64
	if err := e.DB.Model(model).Where("group_id = ?", groupID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) group(t *testing.T, id int64) store.Group {
	t.Helper()
	var g store.Group
	if err := e.DB.Take(&g, id).Error; err != nil {
		t.Fatal(err)
	}
	return g
}

type rootGroup struct {
	ID        int64      `json:"id"`
	BotStatus string     `json:"bot_status"`
	LeftAt    *time.Time `json:"left_at"`
	PurgeAt   *time.Time `json:"purge_at"`
	PurgedAt  *time.Time `json:"purged_at"`
	KV        struct {
		Used  int64 `json:"used"`
		Limit int   `json:"limit"`
	} `json:"kv"`
	Blueprints struct {
		Limit  int  `json:"limit"`
		Custom bool `json:"custom"`
	} `json:"blueprints"`
}

func (e *env) rootGroup(t *testing.T, id int64) rootGroup {
	t.Helper()
	page := testutil.Do[struct {
		Items []rootGroup `json:"items"`
	}](t, e.Root(t), http.MethodGet, "/api/root/groups?limit=100", nil, http.StatusOK)
	for _, g := range page.Items {
		if g.ID == id {
			return g
		}
	}
	t.Fatalf("group %d not in /api/root/groups", id)
	return rootGroup{}
}

func (e *env) sweep(t *testing.T) {
	t.Helper()
	if err := e.Retention.Sweep(t.Context()); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
}

func (e *env) kickBot(t *testing.T) {
	t.Helper()
	e.TG.KickBot(e.G.ChatID, e.G.Owner)
	e.WaitGroup(t, e.G.ChatID, func(g *store.Group) bool { return g.BotStatus == store.BotStatusLeft })
}

func (e *env) addBotBack(t *testing.T) {
	t.Helper()
	e.TG.AddBot(e.G.ChatID, e.G.Owner)
	e.TG.SetBotAdmin(e.G.ChatID, true)
	e.WaitGroup(t, e.G.ChatID, func(g *store.Group) bool {
		return g.BotStatus == store.BotStatusPresent && g.AdminsSyncedAt != nil
	})
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}
