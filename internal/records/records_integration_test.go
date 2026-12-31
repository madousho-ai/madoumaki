//go:build integration

package records

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil/testdb"
)

var recordAt = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

type recordFixture struct {
	db                *gorm.DB
	svc               *Service
	groupID, commitID int64
	main, ad, wel     FrameBlueprint
}

// One group whose head commit holds the main blueprint and the sub blueprints 广告检测 and 欢迎.
func seedRecordGroup(t *testing.T) recordFixture {
	t.Helper()
	ctx := context.Background()
	db := testdb.Open(t)
	g := &store.Group{ChatID: -1001, Title: "测试群", Type: "supergroup", BotStatus: store.BotStatusPresent, JoinedAt: recordAt}
	if err := store.CreateGroup(ctx, db, g); err != nil {
		t.Fatal(err)
	}
	mb, err := store.EnsureMainBlueprint(ctx, db, g.ID, 1001, "")
	if err != nil {
		t.Fatal(err)
	}
	f := recordFixture{db: db, groupID: g.ID}
	f.main = FrameBlueprint{ID: mb.ID, Key: "main", Name: "主蓝图", Version: 1}
	f.ad = FrameBlueprint{ID: insertSub(t, db, g.ID, "k3f9a2"), Key: "k3f9a2", Name: "广告检测", Version: 1}
	f.wel = FrameBlueprint{ID: insertSub(t, db, g.ID, "k77xq1"), Key: "k77xq1", Name: "欢迎", Version: 1}
	var items []store.BlueprintCommitItem
	for _, bp := range []FrameBlueprint{f.main, f.ad, f.wel} {
		v := &store.BlueprintVersion{BlueprintID: bp.ID, GroupID: g.ID, Version: 1, Graph: `{"schema":4}`, SavedBy: 1001, SavedAt: recordAt}
		if err := store.InsertVersion(ctx, db, v); err != nil {
			t.Fatal(err)
		}
		items = append(items, store.BlueprintCommitItem{BlueprintID: bp.ID, VersionID: v.ID, Name: bp.Name})
	}
	c := &store.BlueprintCommit{GroupID: g.ID, Kind: store.CommitKindNormal, CommittedBy: 1001, CreatedAt: recordAt}
	if err := store.InsertCommit(ctx, db, c, items); err != nil {
		t.Fatal(err)
	}
	f.commitID = c.ID
	f.svc = New(Options{DB: db, Clock: func() time.Time { return recordAt }})
	return f
}

func insertSub(t *testing.T, db *gorm.DB, groupID int64, key string) int64 {
	t.Helper()
	b := &store.Blueprint{GroupID: groupID, Key: key, NextVersion: 2, CreatedBy: 1001}
	if err := store.InsertBlueprint(context.Background(), db, b); err != nil {
		t.Fatal(err)
	}
	return b.ID
}

func rowCount(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

type recordedRow struct {
	BlueprintID  int64
	RecordedHere bool
}

func recordBlueprintRows(t *testing.T, db *gorm.DB, recordID int64) []recordedRow {
	t.Helper()
	var rows []recordedRow
	if err := db.Table("execution_record_blueprints").Select("blueprint_id, recorded_here").
		Where("record_id = ?", recordID).Order("blueprint_id").Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

// The main blueprint calls 广告检测 twice and 欢迎 once, and the record node was passed in 广告检测.
func (f recordFixture) trace(task string, recorded ...RecordedAt) Trace {
	commit := f.commitID
	return Trace{
		V: TraceVersion, Task: task, GroupID: f.groupID, Commit: &commit, Event: "message", Trigger: TriggerAuto,
		Outcome: OutcomeOK, Labels: []string{"spam"}, Recorded: recorded,
		Main: Frame{Blueprint: f.main, Steps: []Step{
			step("m1"),
			callStep("c1", CallReturned, &Frame{Blueprint: f.ad, Steps: []Step{step("a1")}}),
			callStep("c2", CallReturned, &Frame{Blueprint: f.ad, Steps: []Step{step("a1")}}),
			callStep("c3", CallReturned, &Frame{Blueprint: f.wel, Steps: []Step{step("w1")}}),
			callStep("c4", CallBypassed, nil),
		}},
	}
}

func TestWriteRecordWithoutACommitWritesNothing(t *testing.T) {
	f := seedRecordGroup(t)
	tr := f.trace("9f86d081884c7d659a2feaa0c55ad015", RecordedAt{Blueprint: "k3f9a2", Node: "a1"})
	tr.Commit = nil
	err := f.svc.WriteRecord(context.Background(), tr)
	if err == nil || err.Error() != "trace: execution record needs a commit" {
		t.Fatalf("WriteRecord err = %v, want \"trace: execution record needs a commit\"", err)
	}
	for _, table := range []string{"execution_records", "execution_record_blueprints", "execution_record_labels"} {
		if n := rowCount(t, f.db, table); n != 0 {
			t.Errorf("%s rows = %d, want 0", table, n)
		}
	}
}

func TestWriteRecordStoresCommitTaskAndOneRowPerEnteredSubBlueprint(t *testing.T) {
	f := seedRecordGroup(t)
	ctx := context.Background()
	if err := f.svc.WriteRecord(ctx, f.trace("9f86d081884c7d659a2feaa0c55ad015", RecordedAt{Blueprint: "k3f9a2", Node: "a1"})); err != nil {
		t.Fatalf("WriteRecord: %v", err)
	}
	id, err := store.RecordByTask(ctx, f.db, f.groupID, "9f86d081884c7d659a2feaa0c55ad015")
	if err != nil {
		t.Fatalf("RecordByTask: %v", err)
	}
	r, err := store.GetRecord(ctx, f.db, f.groupID, id)
	if err != nil {
		t.Fatal(err)
	}
	if r.CommitID != f.commitID || r.TaskID != "9f86d081884c7d659a2feaa0c55ad015" || r.Trigger != "auto" || r.Event != "message" {
		t.Fatalf("record = commit %d task %q trigger %q event %q; want commit %d task 9f86d081884c7d659a2feaa0c55ad015 trigger auto event message",
			r.CommitID, r.TaskID, r.Trigger, r.Event, f.commitID)
	}
	want := []recordedRow{{f.ad.ID, true}, {f.wel.ID, false}}
	if got := recordBlueprintRows(t, f.db, id); !slices.Equal(got, want) {
		t.Fatalf("execution_record_blueprints = %v, want %v (广告检测 recorded here, 欢迎 not, main absent)", got, want)
	}
}

func TestWriteRecordMarksNoSubBlueprintWhenTheRecordNodeWasInMain(t *testing.T) {
	f := seedRecordGroup(t)
	ctx := context.Background()
	if err := f.svc.WriteRecord(ctx, f.trace("9f86d081884c7d659a2feaa0c55ad016", RecordedAt{Blueprint: "main", Node: "m1"})); err != nil {
		t.Fatalf("WriteRecord: %v", err)
	}
	id, err := store.RecordByTask(ctx, f.db, f.groupID, "9f86d081884c7d659a2feaa0c55ad016")
	if err != nil {
		t.Fatal(err)
	}
	want := []recordedRow{{f.ad.ID, false}, {f.wel.ID, false}}
	if got := recordBlueprintRows(t, f.db, id); !slices.Equal(got, want) {
		t.Fatalf("execution_record_blueprints = %v, want %v", got, want)
	}
}

func TestFindByTraceFindsTheRecordFromEitherTraceID(t *testing.T) {
	f := seedRecordGroup(t)
	ctx := context.Background()
	task := "9f86d081884c7d659a2feaa0c55ad015"
	if err := f.svc.WriteRecord(ctx, f.trace(task, RecordedAt{Blueprint: "k3f9a2", Node: "a1"})); err != nil {
		t.Fatalf("WriteRecord: %v", err)
	}
	id, err := store.RecordByTask(ctx, f.db, f.groupID, task)
	if err != nil {
		t.Fatal(err)
	}
	for _, traceID := range []string{task, SubTraceID(task, f.ad.ID)} {
		got, err := f.svc.FindByTrace(ctx, f.groupID, traceID)
		if err != nil || got != id {
			t.Errorf("FindByTrace(%q) = %d, %v; want %d, nil", traceID, got, err, id)
		}
	}
	if _, err := f.svc.FindByTrace(ctx, f.groupID+1, task); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("FindByTrace(another group) err = %v, want ErrNotFound", err)
	}
}

func TestWriteRecordForAnAlreadyRecordedTaskAddsNoRows(t *testing.T) {
	f := seedRecordGroup(t)
	ctx := context.Background()
	tr := f.trace("9f86d081884c7d659a2feaa0c55ad015", RecordedAt{Blueprint: "k3f9a2", Node: "a1"})
	if err := f.svc.WriteRecord(ctx, tr); err != nil {
		t.Fatalf("first WriteRecord: %v", err)
	}
	if err := f.svc.WriteRecord(ctx, tr); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("second WriteRecord err = %v, want ErrDuplicate", err)
	}
	if n := rowCount(t, f.db, "execution_records"); n != 1 {
		t.Errorf("execution_records = %d, want 1", n)
	}
	if n := rowCount(t, f.db, "execution_record_blueprints"); n != 2 {
		t.Errorf("execution_record_blueprints = %d, want 2", n)
	}
}
