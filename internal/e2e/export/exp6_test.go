//go:build integration

package export_test

import (
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// EXP-6: one export a day per group, whoever submits; a canceled one gives its slot back; two
// concurrent submits yield exactly one 201 and one 429. 双库.
func TestEXP6_DailyLimit(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	clk.Set(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC))
	e := start(t, testutil.AppOptions{Clock: clk}, testutil.GroupOptions{Owner: ownerID, Admins: []int64{adminID}, Members: []int64{senderID}})
	e.setSettings(t, settings{LimitCount: 1, LimitPeriod: "day"})
	e.recordAll(t)
	e.send(t, senderID, "一条", 1)
	e.Owner.Put(t, testutil.GroupPath(e.G.ID, "record-export-delegation"), map[string]any{"enabled": true}).MustStatus(t, http.StatusOK)
	admin := e.Login(t, adminID)

	var first exportItem
	e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).JSON(t, &first)
	for _, c := range []*testutil.Client{e.Owner, admin} {
		r := e.submit(t, c, map[string]any{}).MustReason(t, http.StatusTooManyRequests, "rate_limited")
		// 10:00 to the next UTC midnight is 14h; the fake clock follows real time, so allow a few seconds.
		ra, err := strconv.Atoi(r.Header.Get("Retry-After"))
		if err != nil || ra > 50400 || ra < 50390 {
			t.Errorf("Retry-After = %q, want about 50400", r.Header.Get("Retry-After"))
		}
	}
	e.Owner.Post(t, exportsPath(e.G.ID, strconv.FormatInt(first.ID, 10), "cancel"), nil).MustStatus(t, http.StatusNoContent)
	if got := e.item(t, e.Owner, first.ID); got.Status != "canceled" || got.CountsTowardLimit {
		t.Errorf("canceled export = %+v, want canceled, not counted", got)
	}
	e.submit(t, admin, map[string]any{}).MustStatus(t, http.StatusCreated)

	for round := range 5 {
		clk.Advance(24 * time.Hour)
		var wg sync.WaitGroup
		statuses := make([]int, 2)
		for i, c := range []*testutil.Client{e.Owner, admin} {
			wg.Go(func() { statuses[i] = e.submit(t, c, map[string]any{}).Status })
		}
		wg.Wait()
		slices.Sort(statuses)
		if statuses[0] != http.StatusCreated || statuses[1] != http.StatusTooManyRequests {
			t.Fatalf("round %d: concurrent submits answered %v, want one 201 and one 429", round, statuses)
		}
	}
}
