//go:build integration

package data_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

func (e *env) usageAt(t *testing.T, at time.Time) int64 {
	t.Helper()
	r := store.UsageRecord{At: at, GroupID: e.G.ID, LLMUpstreamKind: "platform", LLMUpstreamID: 1, RequestedModel: "m",
		KeyType: "platform", Outcome: "ok", Source: "blueprint"}
	if err := store.InsertUsageRecord(t.Context(), e.DB, &r); err != nil {
		t.Fatal(err)
	}
	return r.ID
}

func (e *env) usageIDs(t *testing.T) []int64 {
	t.Helper()
	var ids []int64
	if err := e.DB.Model(&store.UsageRecord{}).Where("group_id = ?", e.G.ID).Order("id").Pluck("id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

// DATA-6: usage rows are kept usage_days plus two whole days; 30 is below the minimum; null keeps
// them all.
func TestDATA6_UsageRetention(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	e := start(t, testutil.AppOptions{Clock: clk}, testutil.GroupOptions{})
	settings := "/api/root/retention-settings"
	set := func(usageDays any) *testutil.Resp {
		return e.Root(t).Put(t, settings, map[string]any{"records": 10000, "days": 90, "usage_days": usageDays})
	}
	now := clk.Now()
	old := e.usageAt(t, now.Add(-43*24*time.Hour))
	kept := e.usageAt(t, now.Add(-41*24*time.Hour))

	set(30).MustReason(t, http.StatusUnprocessableEntity, "invalid_input")

	set(nil).MustStatus(t, http.StatusOK)
	e.sweep(t)
	if got := e.usageIDs(t); len(got) != 2 {
		t.Fatalf("with usage_days null %d usage rows are left, want 2", len(got))
	}

	set(40).MustStatus(t, http.StatusOK)
	e.sweep(t)
	if got := e.usageIDs(t); len(got) != 1 || got[0] != kept {
		t.Errorf("with usage_days 40 rows left = %v, want only the 41-day-old %d (the 43-day-old is %d)", got, kept, old)
	}
}
