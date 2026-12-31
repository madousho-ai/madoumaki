//go:build integration

package data_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// cloneRecords copies the group's only record n times; a real trace makes the copies readable
// everywhere records are, and inserting them is far faster than running the pipeline n times. Each
// copy gets its own task ID, as a group has at most one record per task.
func (e *env) cloneRecords(t *testing.T, groupID int64, n int) {
	t.Helper()
	var src store.ExecutionRecord
	if err := e.DB.Where("group_id = ?", groupID).Order("id").Take(&src).Error; err != nil {
		t.Fatal(err)
	}
	rows := make([]store.ExecutionRecord, n)
	for i := range rows {
		r := src
		r.ID = 0
		r.TaskID = cloneTask(src.TaskID, i)
		rows[i] = r
	}
	if err := e.DB.Omit("Group", "Commit").CreateInBatches(&rows, 200).Error; err != nil {
		t.Fatal(err)
	}
}

func cloneTask(task string, i int) string { return task + "-clone-" + strconv.Itoa(i) }

type deleted struct {
	Deleted   int   `json:"deleted"`
	Remaining int64 `json:"remaining"`
}

func (e *env) maxRecordID(t *testing.T, groupID int64) int64 {
	t.Helper()
	var id int64
	if err := e.DB.Model(&store.ExecutionRecord{}).Where("group_id = ?", groupID).Select("MAX(id)").Scan(&id).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

// DATA-3: deleting by filter takes 500 a time up to max_id, leaves newer records, and never touches
// another group's records.
func TestDATA3_ManualDelete(t *testing.T) {
	t.Parallel()
	e := start(t, testutil.AppOptions{}, testutil.GroupOptions{Members: []int64{20}})
	bp.CommitMain(t, e, e.G.ID, e.Owner.TelegramID, chainRecord())
	e.send(t, 20, "第一条", 1)
	e.cloneRecords(t, e.G.ID, 599)
	maxID := e.maxRecordID(t, e.G.ID)
	del := testutil.GroupPath(e.G.ID, "records", "delete")

	first := testutil.Do[deleted](t, e.Owner, http.MethodPost, del, map[string]any{"filter": map[string]any{}, "max_id": maxID}, http.StatusOK)
	if first != (deleted{Deleted: 500, Remaining: 100}) {
		t.Fatalf("first delete = %+v, want {500 100}", first)
	}
	e.send(t, 20, "中间新来的", 101)
	second := testutil.Do[deleted](t, e.Owner, http.MethodPost, del, map[string]any{"filter": map[string]any{}, "max_id": maxID}, http.StatusOK)
	if second != (deleted{Deleted: 100, Remaining: 0}) {
		t.Fatalf("second delete = %+v, want {100 0}", second)
	}
	var left []store.ExecutionRecord
	if err := e.DB.Where("group_id = ?", e.G.ID).Find(&left).Error; err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].ID <= maxID {
		t.Fatalf("records left = %d (first id %v), want only the one written after max_id %d", len(left), left, maxID)
	}

	b := e.ServeGroup(t, testutil.GroupOptions{Owner: e.G.Owner, Members: []int64{20}})
	bp.CommitMain(t, e, b.ID, e.Owner.TelegramID, chainRecord())
	e.TG.PushGroupText(b.ChatID, 20, "乙群的")
	bRec := e.WaitRecords(t, b.ID, 1, recordWait)[0]
	cross := testutil.Do[deleted](t, e.Owner, http.MethodPost, del, map[string]any{"ids": []int64{bRec.ID}}, http.StatusOK)
	if cross != (deleted{}) {
		t.Errorf("deleting group B's record through group A = %+v, want {0 0}", cross)
	}
	if n := e.count(t, &store.ExecutionRecord{}, b.ID); n != 1 {
		t.Errorf("group B has %d records, want 1", n)
	}
	e.Owner.Get(t, testutil.GroupPath(b.ID, "records", id(bRec.ID))).MustStatus(t, http.StatusOK)
}
