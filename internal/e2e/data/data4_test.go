//go:build integration

package data_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/imaging"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// tagRecords gives each of the group's records without a label the label and a strong image ref to
// key, the way a record node stores them.
func (e *env) tagRecords(t *testing.T, label, key string) {
	t.Helper()
	var rs []store.ExecutionRecord
	if err := e.DB.Where("group_id = ? AND id NOT IN (?)", e.G.ID,
		e.DB.Model(&store.ExecutionRecordLabel{}).Select("record_id")).Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if err := store.InsertRecordLabels(t.Context(), e.DB, r.ID, e.G.ID, []string{label}); err != nil {
			t.Fatal(err)
		}
		if err := store.InsertImageRefs(t.Context(), e.DB, []store.ImageRef{{GroupID: e.G.ID, Key: key, Strong: true, RecordID: &r.ID}}); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *env) distinctVersions(t *testing.T) []int {
	t.Helper()
	var vs []int
	if err := e.DB.Model(&store.BlueprintVersion{}).Where("group_id = ?", e.G.ID).Order("version").Pluck("version", &vs).Error; err != nil {
		t.Fatal(err)
	}
	return vs
}

// DATA-4: with a 100-record limit Sweep keeps the newest 100 and takes the deleted records' labels,
// image refs and the old version only they used with them.
func TestDATA4_SweepByCount(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	e := start(t, testutil.AppOptions{Clock: clk}, testutil.GroupOptions{Members: []int64{20}})
	e.Root(t).Put(t, "/api/root/retention-settings", map[string]any{"records": 100, "days": nil, "usage_days": nil}).MustStatus(t, http.StatusOK)
	if err := e.Images.Put(t.Context(), "keyOld", imaging.Image{PNG: []byte("\x89PNG-old"), Width: 1, Height: 1}, false); err != nil {
		t.Fatal(err)
	}
	if err := e.Images.Put(t.Context(), "keyNew", imaging.Image{PNG: []byte("\x89PNG-new"), Width: 1, Height: 1}, false); err != nil {
		t.Fatal(err)
	}
	bpID := e.EnableBlueprint(t, e.Owner, e.G.ID, "rec", chainRecord())
	e.send(t, 20, "旧版本", 1)
	e.cloneRecords(t, e.G.ID, 49)
	e.tagRecords(t, "old", "keyOld")
	oldMax := e.maxRecordID(t, e.G.ID)

	e.Owner.Post(t, testutil.GroupPath(e.G.ID, "blueprints", id(bpID), "versions"),
		map[string]any{"base_version": 1, "graph": bp.Chain(bp.Message, bp.Record().Name("记录2"))}).MustStatus(t, http.StatusCreated)
	e.send(t, 20, "新版本", 51)
	var newest store.ExecutionRecord
	if err := e.DB.Where("group_id = ? AND id > ?", e.G.ID, oldMax).Take(&newest).Error; err != nil {
		t.Fatal(err)
	}
	clones := make([]store.ExecutionRecord, 99)
	for i := range clones {
		clones[i] = newest
		clones[i].ID = 0
	}
	if err := e.DB.Omit("Group", "Version").CreateInBatches(&clones, 100).Error; err != nil {
		t.Fatal(err)
	}
	e.tagRecords(t, "new", "keyNew")
	if got := e.distinctVersions(t); len(got) != 2 {
		t.Fatalf("versions before Sweep = %v, want [1 2]", got)
	}

	// Past the GC grace for version 1, which was replaced when version 2 was saved.
	clk.Advance(2 * time.Hour)
	e.sweep(t)

	var left []int64
	if err := e.DB.Model(&store.ExecutionRecord{}).Where("group_id = ?", e.G.ID).Order("id").Pluck("id", &left).Error; err != nil {
		t.Fatal(err)
	}
	if len(left) != 100 || left[0] != oldMax+1 {
		t.Fatalf("after Sweep %d records are left starting at %v, want the 100 newer than %d", len(left), left[:min(1, len(left))], oldMax)
	}
	var labels []string
	if err := e.DB.Model(&store.ExecutionRecordLabel{}).Where("group_id = ?", e.G.ID).Distinct("label").Pluck("label", &labels).Error; err != nil {
		t.Fatal(err)
	}
	if len(labels) != 1 || labels[0] != "new" {
		t.Errorf("labels left = %v, want [new]", labels)
	}
	if n := e.count(t, &store.ExecutionRecordLabel{}, e.G.ID); n != 100 {
		t.Errorf("label rows left = %d, want 100", n)
	}
	var refKeys []string
	if err := e.DB.Model(&store.ImageRef{}).Where("group_id = ?", e.G.ID).Distinct("image_key").Pluck("image_key", &refKeys).Error; err != nil {
		t.Fatal(err)
	}
	if len(refKeys) != 1 || refKeys[0] != "keyNew" {
		t.Errorf("image refs left for keys %v, want [keyNew]", refKeys)
	}
	if got := e.distinctVersions(t); len(got) != 1 || got[0] != 2 {
		t.Errorf("versions after Sweep = %v, want [2]", got)
	}
}

// DATA-4: with days set to 1, Sweep deletes records and action logs from two days ago.
func TestDATA4_SweepByDays(t *testing.T) {
	t.Parallel()
	clk := testutil.NewClock()
	e := start(t, testutil.AppOptions{Clock: clk}, testutil.GroupOptions{Members: []int64{20}})
	e.Root(t).Put(t, "/api/root/retention-settings", map[string]any{"records": nil, "days": 1, "usage_days": nil}).MustStatus(t, http.StatusOK)
	e.EnableBlueprint(t, e.Owner, e.G.ID, "rec", bp.Chain(bp.Message, bp.Delete(), bp.Record()))
	e.send(t, 20, "两天前", 1)
	e.WaitIdle(t)
	oldRecords, oldLogs := e.count(t, &store.ExecutionRecord{}, e.G.ID), e.count(t, &store.ActionLog{}, e.G.ID)
	if oldRecords != 1 || oldLogs != 1 {
		t.Fatalf("before: %d records, %d action logs, want 1 and 1", oldRecords, oldLogs)
	}

	clk.Advance(48 * time.Hour)
	e.send(t, 20, "刚才", 2)
	e.WaitIdle(t)
	e.sweep(t)

	var rs []store.ExecutionRecord
	if err := e.DB.Where("group_id = ?", e.G.ID).Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	var logs []store.ActionLog
	if err := e.DB.Where("group_id = ?", e.G.ID).Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || len(logs) != 1 {
		t.Fatalf("after Sweep %d records and %d action logs, want only today's 1 and 1", len(rs), len(logs))
	}
	if age := clk.Now().Sub(rs[0].CreatedAt); age > time.Hour {
		t.Errorf("the record left is %v old, want today's", age)
	}
	if age := clk.Now().Sub(logs[0].CreatedAt); age > time.Hour {
		t.Errorf("the action log left is %v old, want today's", age)
	}
}
