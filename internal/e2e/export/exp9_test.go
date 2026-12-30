//go:build integration

package export_test

import (
	"net/http"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// EXP-9: an expired export cannot be downloaded and Clean removes its file; deleting one does not give
// the slot back; after the group's data is purged its exports are gone from the list.
func TestEXP9_ExpireDeletePurge(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	clk.Set(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC))
	var objects string
	e := start(t, testutil.AppOptions{Clock: clk, Configure: func(c *config.Config) {
		objects = c.Exports.Backends["local"].Dir
		c.Groups.RetentionAfterLeft = time.Hour
	}}, testutil.GroupOptions{Owner: ownerID, Members: []int64{senderID}})
	e.setSettings(t, settings{LimitCount: 1, LimitPeriod: "day", TTLDays: 1})
	e.recordAll(t)
	e.send(t, senderID, "一条", 1)
	zips := func(token string) int {
		m, err := filepath.Glob(filepath.Join(objects, token, "*.zip"))
		if err != nil {
			t.Fatal(err)
		}
		return len(m)
	}
	row := func(id int64) store.RecordExport {
		var r store.RecordExport
		if err := e.DB.Take(&r, id).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}

	a := e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).ID(t)
	e.runBatch(t)
	token := row(a).ObjectToken
	if n := zips(token); n != 1 {
		t.Fatalf("ready export has %d stored zips, want 1", n)
	}
	clk.Advance(25 * time.Hour)
	e.Owner.Get(t, exportsPath(e.G.ID, strconv.FormatInt(a, 10), "download")).MustReason(t, http.StatusConflict, "not_ready")
	e.clean(t)
	if got := e.item(t, e.Owner, a).Status; got != "expired" {
		t.Errorf("after Clean status = %s, want expired", got)
	}
	if n := zips(token); n != 0 {
		t.Errorf("after Clean %d zips are left, want 0", n)
	}
	e.Owner.Get(t, exportsPath(e.G.ID, strconv.FormatInt(a, 10), "download")).MustReason(t, http.StatusConflict, "not_ready")

	b := e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).ID(t)
	e.runBatch(t)
	e.Owner.Delete(t, exportsPath(e.G.ID, strconv.FormatInt(b, 10))).MustStatus(t, http.StatusNoContent)
	if got := e.item(t, e.Owner, b); got.Status != "deleted" || !got.CountsTowardLimit {
		t.Errorf("deleted export = %+v, want deleted and still counted", got)
	}
	e.submit(t, e.Owner, map[string]any{}).MustReason(t, http.StatusTooManyRequests, "rate_limited")
	if l := e.list(t, e.Owner); l.Total != 2 {
		t.Fatalf("before the purge the list has %d exports, want 2", l.Total)
	}

	e.TG.KickBot(e.G.ChatID, e.G.Owner)
	e.WaitGroup(t, e.G.ChatID, func(g *store.Group) bool { return g.BotStatus == store.BotStatusLeft })
	clk.Advance(2 * time.Hour)
	if err := e.Retention.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.TG.AddBot(e.G.ChatID, e.G.Owner)
	e.TG.SetBotAdmin(e.G.ChatID, true)
	e.WaitGroup(t, e.G.ChatID, func(g *store.Group) bool { return g.BotStatus == store.BotStatusPresent && g.AdminsSyncedAt != nil })
	if l := e.list(t, e.Owner); l.Total != 0 || len(l.Items) != 0 {
		t.Errorf("after the purge the export list = %+v, want empty", l)
	}
}
