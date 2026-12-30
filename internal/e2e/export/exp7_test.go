//go:build integration

package export_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

func (e *env) statuses(t *testing.T, ids []int64) []string {
	t.Helper()
	out := make([]string, len(ids))
	for i, id := range ids {
		var r store.RecordExport
		if err := e.DB.Take(&r, id).Error; err != nil {
			t.Fatal(err)
		}
		out[i] = r.Status
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (e *env) submitN(t *testing.T, n int) []int64 {
	t.Helper()
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = e.submit(t, e.Owner, map[string]any{}).MustStatus(t, 201).ID(t)
	}
	return ids
}

// EXP-7: batches only start inside the window, take at most concurrency exports and wait the gap;
// two schedulers never pack one export twice. 双库.
func TestEXP7_WindowAndBatches(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	var objects string
	e := start(t, testutil.AppOptions{Clock: clk, Configure: func(c *config.Config) { objects = c.Exports.Backends["local"].Dir }},
		testutil.GroupOptions{Owner: ownerID, Members: []int64{senderID}})
	e.setSettings(t, settings{WindowStart: "03:00", WindowEnd: "06:00", Concurrency: 4, GapMin: 5})
	e.recordAll(t)
	e.send(t, senderID, "一条", 1)

	ids := e.submitN(t, 6)
	q, r := "queued", "ready"
	clk.Set(time.Date(2026, 12, 22, 2, 59, 0, 0, time.UTC))
	e.runBatch(t)
	if got := e.statuses(t, ids); !equal(got, []string{q, q, q, q, q, q}) {
		t.Fatalf("at 02:59 statuses = %v, want all queued", got)
	}
	clk.Set(time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC))
	e.runBatch(t)
	if got := e.statuses(t, ids); !equal(got, []string{r, r, r, r, q, q}) {
		t.Fatalf("at 03:00 statuses = %v, want the first 4 ready", got)
	}
	clk.Advance(4 * time.Minute)
	e.runBatch(t)
	if got := e.statuses(t, ids); !equal(got, []string{r, r, r, r, q, q}) {
		t.Fatalf("4 minutes after the batch statuses = %v, want the last 2 still queued", got)
	}
	clk.Advance(time.Minute + time.Second)
	e.runBatch(t)
	if got := e.statuses(t, ids); !equal(got, []string{r, r, r, r, r, r}) {
		t.Fatalf("5 minutes after the batch statuses = %v, want all ready", got)
	}

	peer := e.StartPeer(t, "worker")
	more := e.submitN(t, 4)
	clk.Advance(5*time.Minute + time.Second)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() { errs[0] = e.RecordExports.RunBatch(t.Context()) })
	wg.Go(func() { errs[1] = peer.Started.RecordExports.RunBatch(t.Context()) })
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("RunBatch errors: %v, %v", errs[0], errs[1])
	}
	for _, id := range more {
		var x store.RecordExport
		if err := e.DB.Take(&x, id).Error; err != nil {
			t.Fatal(err)
		}
		if x.Status != r || x.AttemptNo != 1 || x.PublishedAttempt != 1 {
			t.Errorf("export %d: status %s attempt %d published %d, want ready packed once", id, x.Status, x.AttemptNo, x.PublishedAttempt)
		}
	}
	zips, err := filepath.Glob(filepath.Join(objects, "*", "*.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if len(zips) != 10 {
		entries, _ := os.ReadDir(objects)
		t.Errorf("storage holds %d zips (%v), want one per export, 10", len(zips), entries)
	}
}
