//go:build integration

package export_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// crash leaves the state a scheduler process leaves when it dies while packing export id: it holds
// the lease and has started the export, and has written a partial object and a temp file. A test
// cannot kill a goroutine mid-pack, so the dead process's steps are taken with the store functions
// the scheduler itself uses.
func (e *env) crash(t *testing.T, clk *testutil.Clock, id int64, objects, temp string) {
	t.Helper()
	now := clk.Now()
	err := e.DB.Transaction(func(tx *gorm.DB) error {
		l, ok, err := store.AcquireExportLease(t.Context(), tx, "dead-process", now, now.Add(90*time.Second))
		if err != nil || !ok {
			t.Fatalf("dead process lease: ok=%v err=%v", ok, err)
		}
		_, err = store.StartRecordExport(t.Context(), tx, id, l.Generation, now, "local", fmt.Sprintf("dead%028d", id))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var r store.RecordExport
	if err := e.DB.Take(&r, id).Error; err != nil {
		t.Fatal(err)
	}
	if r.Status != store.RecordExportRunning {
		t.Fatalf("export %d is %s after the dead process started it", id, r.Status)
	}
	dir := filepath.Join(objects, r.ObjectToken)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(r.AttemptNo)+".zip"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, "madoumaki-export-"+strconv.FormatInt(id, 10)+"-"+strconv.Itoa(r.AttemptNo)+".zip"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Past the dead process's 90s lease.
	clk.Advance(91 * time.Second)
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// EXP-8: an export whose packer died is taken over after the lease expires and packed again from the
// start; the third death fails it as system without using up the quota; Clean leaves no stray files.
func TestEXP8_TakeOverAfterCrash(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	var objects, temp string
	e := start(t, testutil.AppOptions{Clock: clk, Configure: func(c *config.Config) {
		objects, temp = c.Exports.Backends["local"].Dir, c.Exports.TempDir
	}}, testutil.GroupOptions{Owner: ownerID, Members: []int64{senderID}})
	e.setSettings(t, settings{LimitCount: 2, LimitPeriod: "day"})
	e.recordAll(t)
	e.send(t, senderID, "一条", 1)
	row := func(id int64) store.RecordExport {
		var r store.RecordExport
		if err := e.DB.Take(&r, id).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}

	a := e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).ID(t)
	e.crash(t, clk, a, objects, temp)
	e.runBatch(t)
	if r := row(a); r.Status != store.RecordExportQueued || r.FailureCount != 1 {
		t.Fatalf("after take-over export = %s with %d failures, want queued with 1", r.Status, r.FailureCount)
	}
	e.runBatch(t)
	if r := row(a); r.Status != store.RecordExportReady || r.AttemptNo != 2 || r.PublishedAttempt != 2 {
		t.Fatalf("after repacking export = %s attempt %d published %d, want ready, attempt 2 published", r.Status, r.AttemptNo, r.PublishedAttempt)
	}
	p, _ := e.download(t, e.Owner, a)
	if len(p.lines) != 1 {
		t.Errorf("repacked export has %d lines, want 1", len(p.lines))
	}

	b := e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).ID(t)
	for i := range 3 {
		e.crash(t, clk, b, objects, temp)
		e.runBatch(t)
		if want := []string{store.RecordExportQueued, store.RecordExportQueued, store.RecordExportFailed}[i]; row(b).Status != want {
			t.Fatalf("after death %d export = %s, want %s", i+1, row(b).Status, want)
		}
	}
	got := e.item(t, e.Owner, b)
	if got.Status != "failed" || got.FailReason == nil || *got.FailReason != "system" || got.CountsTowardLimit {
		t.Errorf("after the third death export = %+v, want failed/system, not counted", got)
	}
	e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated)

	e.clean(t)
	if left := files(t, temp); len(left) != 0 {
		t.Errorf("temp dir after Clean holds %v, want nothing", left)
	}
	want := filepath.Join(row(a).ObjectToken, "2.zip")
	if left := files(t, objects); len(left) != 1 || left[0] != want {
		t.Errorf("storage after Clean holds %v, want only the published %s", left, want)
	}
}
