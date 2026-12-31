//go:build integration

package store_test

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

var at = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func newGroup(t *testing.T, db *gorm.DB, chatID int64) int64 {
	t.Helper()
	g := &store.Group{ChatID: chatID, Title: "测试群", Type: "supergroup", BotStatus: store.BotStatusPresent, JoinedAt: at}
	if err := store.CreateGroup(context.Background(), db, g); err != nil {
		t.Fatalf("create group: %v", err)
	}
	return g.ID
}

func newMain(t *testing.T, db *gorm.DB, groupID int64) int64 {
	t.Helper()
	b, err := store.EnsureMainBlueprint(context.Background(), db, groupID, 1001, "")
	if err != nil {
		t.Fatalf("ensure main blueprint: %v", err)
	}
	return b.ID
}

func newSub(t *testing.T, db *gorm.DB, groupID int64, key string) int64 {
	t.Helper()
	b := &store.Blueprint{GroupID: groupID, Key: key, NextVersion: 1, CreatedBy: 1001}
	if err := store.InsertBlueprint(context.Background(), db, b); err != nil {
		t.Fatalf("insert blueprint %s: %v", key, err)
	}
	return b.ID
}

func newVersion(t *testing.T, db *gorm.DB, groupID, blueprintID int64, version int) int64 {
	t.Helper()
	v := &store.BlueprintVersion{BlueprintID: blueprintID, GroupID: groupID, Version: version, Graph: `{"schema":4}`, SavedBy: 1001, SavedAt: at}
	if err := store.InsertVersion(context.Background(), db, v); err != nil {
		t.Fatalf("insert version: %v", err)
	}
	return v.ID
}

type item struct {
	bp, version int64
	name        string
}

func newCommit(t *testing.T, db *gorm.DB, groupID int64, kind, message string, parent *int64, items ...item) int64 {
	t.Helper()
	c := &store.BlueprintCommit{GroupID: groupID, ParentID: parent, Kind: kind, CommittedBy: 1001, Message: message, CreatedAt: at}
	rows := make([]store.BlueprintCommitItem, len(items))
	for i, it := range items {
		rows[i] = store.BlueprintCommitItem{BlueprintID: it.bp, VersionID: it.version, Name: it.name}
	}
	if err := store.InsertCommit(context.Background(), db, c, rows); err != nil {
		t.Fatalf("insert commit %q: %v", message, err)
	}
	return c.ID
}

func newRecord(t *testing.T, db *gorm.DB, groupID, commitID int64, task string) int64 {
	t.Helper()
	r := &store.ExecutionRecord{CreatedAt: at, GroupID: groupID, CommitID: commitID, Event: store.EventMessage, Trigger: store.TriggerAuto, TaskID: task, Summary: "{}", Trace: "{}"}
	if err := store.InsertRecord(context.Background(), db, r); err != nil {
		t.Fatalf("insert record %s: %v", task, err)
	}
	return r.ID
}

func head(t *testing.T, db *gorm.DB, groupID int64) *int64 {
	t.Helper()
	h, err := store.GetHeadCommitID(context.Background(), db, groupID)
	if err != nil {
		t.Fatalf("get head: %v", err)
	}
	return h
}

func wantHead(t *testing.T, db *gorm.DB, groupID int64, want *int64) {
	t.Helper()
	got := head(t, db, groupID)
	switch {
	case got == nil && want == nil:
	case got == nil || want == nil:
		t.Fatalf("group %d head = %v, want %v", groupID, fmtPtr(got), fmtPtr(want))
	case *got != *want:
		t.Fatalf("group %d head = %d, want %d", groupID, *got, *want)
	}
}

func fmtPtr(p *int64) any {
	if p == nil {
		return "NULL"
	}
	return *p
}

func count(t *testing.T, db *gorm.DB, table, where string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Where(where, args...).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

type commitFixture struct {
	db      *gorm.DB
	groupID int64
	mainID  int64
	c1, c2  int64
}

// Two commits on one group: c1 (main only), c2 (main + one sub), parent c1. The head is left empty.
func seedCommits(t *testing.T) commitFixture {
	t.Helper()
	db := testdb.Open(t)
	g := newGroup(t, db, -1001)
	mainID := newMain(t, db, g)
	ad := newSub(t, db, g, "k3f9a2")
	mv1 := newVersion(t, db, g, mainID, 1)
	av1 := newVersion(t, db, g, ad, 1)
	c1 := newCommit(t, db, g, store.CommitKindNormal, "c1", nil, item{mainID, mv1, "主蓝图"})
	c2 := newCommit(t, db, g, store.CommitKindNormal, "c2", &c1, item{mainID, mv1, "主蓝图"}, item{ad, av1, "广告检测"})
	return commitFixture{db: db, groupID: g, mainID: mainID, c1: c1, c2: c2}
}

func TestClaimHeadOnAnEmptyHead(t *testing.T) {
	f := seedCommits(t)
	ok, err := store.ClaimHead(f.db, f.groupID, &f.c1)
	if err != nil || ok {
		t.Fatalf("ClaimHead(old=c1) on empty head = %v, %v; want false, nil", ok, err)
	}
	ok, err = store.ClaimHead(f.db, f.groupID, nil)
	if err != nil || !ok {
		t.Fatalf("ClaimHead(old=nil) on empty head = %v, %v; want true, nil", ok, err)
	}
	wantHead(t, f.db, f.groupID, nil)
}

func TestClaimHeadOnASetHead(t *testing.T) {
	f := seedCommits(t)
	if ok, err := store.AdvanceHead(f.db, f.groupID, nil, f.c2); err != nil || !ok {
		t.Fatalf("AdvanceHead(nil→c2) = %v, %v", ok, err)
	}
	ok, err := store.ClaimHead(f.db, f.groupID, nil)
	if err != nil || ok {
		t.Fatalf("ClaimHead(old=nil) with head c2 = %v, %v; want false, nil", ok, err)
	}
	ok, err = store.ClaimHead(f.db, f.groupID, &f.c1)
	if err != nil || ok {
		t.Fatalf("ClaimHead(old=c1) with head c2 = %v, %v; want false, nil", ok, err)
	}
	ok, err = store.ClaimHead(f.db, f.groupID, &f.c2)
	if err != nil || !ok {
		t.Fatalf("ClaimHead(old=c2) with head c2 = %v, %v; want true, nil", ok, err)
	}
	wantHead(t, f.db, f.groupID, &f.c2)
}

func TestAdvanceHeadOnlyMovesFromTheExpectedOldHead(t *testing.T) {
	f := seedCommits(t)
	ok, err := store.AdvanceHead(f.db, f.groupID, &f.c1, f.c2)
	if err != nil || ok {
		t.Fatalf("AdvanceHead(old=c1) on empty head = %v, %v; want false, nil", ok, err)
	}
	wantHead(t, f.db, f.groupID, nil)

	ok, err = store.AdvanceHead(f.db, f.groupID, nil, f.c1)
	if err != nil || !ok {
		t.Fatalf("AdvanceHead(old=nil→c1) on empty head = %v, %v; want true, nil", ok, err)
	}
	wantHead(t, f.db, f.groupID, &f.c1)

	ok, err = store.AdvanceHead(f.db, f.groupID, nil, f.c2)
	if err != nil || ok {
		t.Fatalf("AdvanceHead(old=nil) with head c1 = %v, %v; want false, nil", ok, err)
	}
	wantHead(t, f.db, f.groupID, &f.c1)

	ok, err = store.AdvanceHead(f.db, f.groupID, &f.c1, f.c2)
	if err != nil || !ok {
		t.Fatalf("AdvanceHead(old=c1→c2) with head c1 = %v, %v; want true, nil", ok, err)
	}
	wantHead(t, f.db, f.groupID, &f.c2)
}

func TestHeadUpdatesDoNotTouchAnotherGroup(t *testing.T) {
	f := seedCommits(t)
	other := newGroup(t, f.db, -1002)
	if ok, err := store.AdvanceHead(f.db, f.groupID, nil, f.c1); err != nil || !ok {
		t.Fatalf("AdvanceHead(group, nil→c1) = %v, %v", ok, err)
	}

	ok, err := store.AdvanceHead(f.db, other, &f.c1, f.c2)
	if err != nil || ok {
		t.Fatalf("AdvanceHead(other, old=c1) = %v, %v; want false, nil", ok, err)
	}
	ok, err = store.ClaimHead(f.db, other, &f.c1)
	if err != nil || ok {
		t.Fatalf("ClaimHead(other, old=c1) = %v, %v; want false, nil", ok, err)
	}
	wantHead(t, f.db, f.groupID, &f.c1)
	wantHead(t, f.db, other, nil)

	if ok, err := store.AdvanceHead(f.db, other, nil, f.c2); err != nil || !ok {
		t.Fatalf("AdvanceHead(other, nil→c2) = %v, %v; want true, nil", ok, err)
	}
	wantHead(t, f.db, f.groupID, &f.c1)
	wantHead(t, f.db, other, &f.c2)
}

func TestTakeNextVersionCountsUpFromOne(t *testing.T) {
	db := testdb.Open(t)
	g := newGroup(t, db, -1001)
	ad := newSub(t, db, g, "k3f9a2")
	ctx := context.Background()
	for _, want := range []int{1, 2} {
		got, err := store.TakeNextVersion(ctx, db, g, ad)
		if err != nil || got != want {
			t.Fatalf("TakeNextVersion = %d, %v; want %d, nil", got, err, want)
		}
	}
	b, err := store.GetBlueprint(ctx, db, g, ad)
	if err != nil {
		t.Fatal(err)
	}
	if b.NextVersion != 3 {
		t.Fatalf("next_version after two takes = %d, want 3", b.NextVersion)
	}
}

func TestTakeNextVersionRejectsAnotherGroupsBlueprint(t *testing.T) {
	db := testdb.Open(t)
	g := newGroup(t, db, -1001)
	other := newGroup(t, db, -1002)
	ad := newSub(t, db, g, "k3f9a2")
	if _, err := store.TakeNextVersion(context.Background(), db, other, ad); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("TakeNextVersion(other group) err = %v, want ErrNotFound", err)
	}
}

func chainMessages(t *testing.T, db *gorm.DB, groupID, start int64, limit int) []string {
	t.Helper()
	cs, err := store.ListCommitChain(context.Background(), db, groupID, start, limit)
	if err != nil {
		t.Fatalf("ListCommitChain: %v", err)
	}
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Message
	}
	return out
}

// c1 ← c2 ← merge, with p (kind=mine, parent c1) written between c2 and merge; merge's
// merge_parent is p, but p is not on the first-parent chain.
func seedMergeChain(t *testing.T) (f commitFixture, merge int64) {
	t.Helper()
	f = seedCommits(t)
	mv := newVersion(t, f.db, f.groupID, f.mainID, 2)
	p := newCommit(t, f.db, f.groupID, store.CommitKindMine, "p", &f.c1, item{f.mainID, mv, "主蓝图"})
	c := &store.BlueprintCommit{GroupID: f.groupID, ParentID: &f.c2, MergeParentID: &p, Kind: store.CommitKindMerge, CommittedBy: 1001, Message: "merge", CreatedAt: at}
	if err := store.InsertCommit(context.Background(), f.db, c, []store.BlueprintCommitItem{{BlueprintID: f.mainID, VersionID: mv, Name: "主蓝图"}}); err != nil {
		t.Fatal(err)
	}
	return f, c.ID
}

func TestListCommitChainFollowsTheFirstParent(t *testing.T) {
	f, merge := seedMergeChain(t)
	if got, want := chainMessages(t, f.db, f.groupID, merge, 10), []string{"merge", "c2", "c1"}; !slices.Equal(got, want) {
		t.Fatalf("chain = %v, want %v", got, want)
	}
}

func TestListCommitChainStopsAtTheLimit(t *testing.T) {
	f, merge := seedMergeChain(t)
	if got, want := chainMessages(t, f.db, f.groupID, merge, 2), []string{"merge", "c2"}; !slices.Equal(got, want) {
		t.Fatalf("chain = %v, want %v", got, want)
	}
}

func TestListCommitChainStopsAtARemovedParent(t *testing.T) {
	f, merge := seedMergeChain(t)
	if err := f.db.Where("id = ?", f.c1).Delete(&store.BlueprintCommit{}).Error; err != nil {
		t.Fatalf("delete c1: %v", err)
	}
	if got, want := chainMessages(t, f.db, f.groupID, merge, 10), []string{"merge", "c2"}; !slices.Equal(got, want) {
		t.Fatalf("chain = %v, want %v", got, want)
	}
}

func TestListCommitChainDoesNotReadAnotherGroupsCommits(t *testing.T) {
	f := seedCommits(t)
	other := newGroup(t, f.db, -1002)
	if got := chainMessages(t, f.db, other, f.c2, 10); len(got) != 0 {
		t.Fatalf("chain from another group's commit = %v, want none", got)
	}
}

func TestGetCommitReturnsItsItemsAndNotAnotherGroupsCommit(t *testing.T) {
	f := seedCommits(t)
	other := newGroup(t, f.db, -1002)
	ctx := context.Background()
	if _, _, err := store.GetCommit(ctx, f.db, other, f.c2); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetCommit(other group) err = %v, want ErrNotFound", err)
	}
	c, items, err := store.GetCommit(ctx, f.db, f.groupID, f.c2)
	if err != nil {
		t.Fatal(err)
	}
	if c.Message != "c2" || c.ParentID == nil || *c.ParentID != f.c1 {
		t.Fatalf("commit = message %q parent %v, want c2 parent %d", c.Message, fmtPtr(c.ParentID), f.c1)
	}
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.Name
	}
	if want := []string{"主蓝图", "广告检测"}; !slices.Equal(names, want) {
		t.Fatalf("items = %v, want %v", names, want)
	}
}

func TestOneExecutionRecordPerTaskInAGroup(t *testing.T) {
	f := seedCommits(t)
	other := newGroup(t, f.db, -1002)
	otherMain := newMain(t, f.db, other)
	oc := newCommit(t, f.db, other, store.CommitKindNormal, "o1", nil, item{otherMain, newVersion(t, f.db, other, otherMain, 1), "主蓝图"})
	newRecord(t, f.db, f.groupID, f.c1, "task-a")

	r := &store.ExecutionRecord{CreatedAt: at, GroupID: f.groupID, CommitID: f.c2, Event: store.EventMessage, Trigger: store.TriggerAuto, TaskID: "task-a", Summary: "{}", Trace: "{}"}
	if err := store.InsertRecord(context.Background(), f.db, r); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("second record for the same task err = %v, want ErrDuplicate", err)
	}
	newRecord(t, f.db, other, oc, "task-a")
	if n := count(t, f.db, "execution_records", "task_id = ?", "task-a"); n != 2 {
		t.Fatalf("records for task-a = %d, want 2 (one per group)", n)
	}
}

// F8: the record → commit foreign key does not cascade, so GC racing a new record fails instead
// of leaving the record pointing nowhere.
func TestACommitAnExecutionRecordPointsAtCannotBeDeleted(t *testing.T) {
	f := seedCommits(t)
	newRecord(t, f.db, f.groupID, f.c2, "task-a")
	err := f.db.Where("id = ?", f.c2).Delete(&store.BlueprintCommit{}).Error
	if !errors.Is(err, gorm.ErrForeignKeyViolated) {
		t.Fatalf("delete referenced commit err = %v, want ErrForeignKeyViolated", err)
	}
	if n := count(t, f.db, "blueprint_commits", "id = ?", f.c2); n != 1 {
		t.Fatalf("referenced commit rows = %d, want 1", n)
	}
	if n := count(t, f.db, "blueprint_commit_items", "commit_id = ?", f.c2); n != 2 {
		t.Fatalf("referenced commit items = %d, want 2", n)
	}
}

func TestDeletingAnUnreferencedCommitCascadesToItsItems(t *testing.T) {
	f := seedCommits(t)
	newRecord(t, f.db, f.groupID, f.c1, "task-a")
	if err := f.db.Where("id = ?", f.c2).Delete(&store.BlueprintCommit{}).Error; err != nil {
		t.Fatalf("delete unreferenced commit: %v", err)
	}
	if n := count(t, f.db, "blueprint_commits", "id = ?", f.c2); n != 0 {
		t.Fatalf("commit rows = %d, want 0", n)
	}
	if n := count(t, f.db, "blueprint_commit_items", "commit_id = ?", f.c2); n != 0 {
		t.Fatalf("commit items = %d, want 0", n)
	}
	if n := count(t, f.db, "blueprint_commit_items", "commit_id = ?", f.c1); n != 1 {
		t.Fatalf("c1 items = %d, want 1", n)
	}
}

// data-model §1.10: purging a group's content clears every blueprint table for that group and
// empties head_commit_id, and leaves other groups alone.
func TestPurgeGroupContentClearsBlueprintsCommitsAndRecords(t *testing.T) {
	ctx := context.Background()
	db := testdb.Open(t)
	seed := func(chatID int64) (groupID, recordID int64, commits []int64) {
		g := newGroup(t, db, chatID)
		mainID := newMain(t, db, g)
		ad := newSub(t, db, g, "k3f9a2")
		mv, av := newVersion(t, db, g, mainID, 1), newVersion(t, db, g, ad, 1)
		c1 := newCommit(t, db, g, store.CommitKindNormal, "c1", nil, item{mainID, mv, "主蓝图"})
		c2 := newCommit(t, db, g, store.CommitKindNormal, "c2", &c1, item{mainID, mv, "主蓝图"}, item{ad, av, "广告检测"})
		if ok, err := store.AdvanceHead(db, g, nil, c2); err != nil || !ok {
			t.Fatalf("AdvanceHead: %v %v", ok, err)
		}
		if err := store.PutBypass(ctx, db, &store.BlueprintBypass{GroupID: g, NodeID: "c9d8e7", CalleeBlueprintID: ad, SetBy: 1001, SetAt: at}); err != nil {
			t.Fatal(err)
		}
		r := newRecord(t, db, g, c2, "task-a")
		if err := store.InsertRecordBlueprints(ctx, db, r, []store.ExecutionRecordBlueprint{{BlueprintID: ad, RecordedHere: true}}); err != nil {
			t.Fatal(err)
		}
		return g, r, []int64{c1, c2}
	}
	g, rec, commits := seed(-1001)
	other, otherRec, otherCommits := seed(-1002)

	if err := db.Transaction(func(tx *gorm.DB) error { return store.PurgeGroupContent(ctx, tx, g, at) }); err != nil {
		t.Fatalf("PurgeGroupContent: %v", err)
	}

	wantHead(t, db, g, nil)
	for _, c := range []struct {
		table, where string
		args         []any
	}{
		{"execution_records", "group_id = ?", []any{g}},
		{"execution_record_blueprints", "record_id = ?", []any{rec}},
		{"blueprint_commit_items", "commit_id IN ?", []any{commits}},
		{"blueprint_commits", "group_id = ?", []any{g}},
		{"blueprint_versions", "group_id = ?", []any{g}},
		{"blueprint_bypasses", "group_id = ?", []any{g}},
		{"blueprints", "group_id = ?", []any{g}},
	} {
		if n := count(t, db, c.table, c.where, c.args...); n != 0 {
			t.Errorf("%s rows of the purged group = %d, want 0", c.table, n)
		}
	}

	wantHead(t, db, other, &otherCommits[1])
	for _, c := range []struct {
		table, where string
		args         []any
		want         int64
	}{
		{"execution_records", "group_id = ?", []any{other}, 1},
		{"execution_record_blueprints", "record_id = ?", []any{otherRec}, 1},
		{"blueprint_commit_items", "commit_id IN ?", []any{otherCommits}, 3},
		{"blueprint_commits", "group_id = ?", []any{other}, 2},
		{"blueprint_versions", "group_id = ?", []any{other}, 2},
		{"blueprint_bypasses", "group_id = ?", []any{other}, 1},
		{"blueprints", "group_id = ?", []any{other}, 2},
	} {
		if n := count(t, db, c.table, c.where, c.args...); n != c.want {
			t.Errorf("%s rows of the other group = %d, want %d", c.table, n, c.want)
		}
	}
}

func TestManySubBlueprintsButOneMainPerGroup(t *testing.T) {
	db := testdb.Open(t)
	ctx := context.Background()
	g := newGroup(t, db, -1001)
	newSub(t, db, g, "k3f9a2")
	newSub(t, db, g, "k77xq1")
	mainID := newMain(t, db, g)

	second := &store.Blueprint{GroupID: g, Key: "kmain2", IsMain: ptr(true), NextVersion: 1, CreatedBy: 1001}
	if err := store.InsertBlueprint(ctx, db, second); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("second is_main=true blueprint err = %v, want ErrDuplicate", err)
	}
	again, err := store.EnsureMainBlueprint(ctx, db, g, 1002, "")
	if err != nil || again.ID != mainID {
		t.Fatalf("EnsureMainBlueprint again = %v, %v; want id %d", again, err, mainID)
	}
	if n := count(t, db, "blueprints", "group_id = ?", g); n != 3 {
		t.Fatalf("blueprints in group = %d, want 3", n)
	}
	other := newGroup(t, db, -1002)
	if _, err := store.EnsureMainBlueprint(ctx, db, other, 1001, ""); err != nil {
		t.Fatalf("main blueprint of another group: %v", err)
	}
}

func bypassNodes(t *testing.T, db *gorm.DB, groupID int64) []string {
	t.Helper()
	bs, err := store.ListBypasses(context.Background(), db, groupID)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = b.NodeID
	}
	return out
}

func seedBypasses(t *testing.T) (db *gorm.DB, g, other int64) {
	t.Helper()
	ctx := context.Background()
	db = testdb.Open(t)
	g, other = newGroup(t, db, -1001), newGroup(t, db, -1002)
	ad, oad := newSub(t, db, g, "k3f9a2"), newSub(t, db, other, "k3f9a2")
	for _, n := range []string{"n1", "n2", "n3"} {
		if err := store.PutBypass(ctx, db, &store.BlueprintBypass{GroupID: g, NodeID: n, CalleeBlueprintID: ad, SetBy: 1001, SetAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutBypass(ctx, db, &store.BlueprintBypass{GroupID: other, NodeID: "n1", CalleeBlueprintID: oad, SetBy: 1001, SetAt: at}); err != nil {
		t.Fatal(err)
	}
	return db, g, other
}

func TestDeleteBypassesNotInKeepsOnlyTheListedNodes(t *testing.T) {
	db, g, other := seedBypasses(t)
	n, err := store.DeleteBypassesNotIn(context.Background(), db, g, []string{"n2", "gone"})
	if err != nil || n != 2 {
		t.Fatalf("DeleteBypassesNotIn = %d, %v; want 2, nil", n, err)
	}
	if got, want := bypassNodes(t, db, g), []string{"n2"}; !slices.Equal(got, want) {
		t.Fatalf("bypasses left = %v, want %v", got, want)
	}
	if got, want := bypassNodes(t, db, other), []string{"n1"}; !slices.Equal(got, want) {
		t.Fatalf("other group's bypasses = %v, want %v", got, want)
	}
}

func TestDeleteBypassesNotInAnEmptySetDeletesAllOfTheGroup(t *testing.T) {
	db, g, other := seedBypasses(t)
	n, err := store.DeleteBypassesNotIn(context.Background(), db, g, nil)
	if err != nil || n != 3 {
		t.Fatalf("DeleteBypassesNotIn(nil) = %d, %v; want 3, nil", n, err)
	}
	if got := bypassNodes(t, db, g); len(got) != 0 {
		t.Fatalf("bypasses left = %v, want none", got)
	}
	if got, want := bypassNodes(t, db, other), []string{"n1"}; !slices.Equal(got, want) {
		t.Fatalf("other group's bypasses = %v, want %v", got, want)
	}
}

func TestHeadCommitItemsAndSubBlueprintCountsOfAGroupThatNeverCommitted(t *testing.T) {
	f := seedCommits(t)
	ctx := context.Background()
	items, err := store.ListHeadCommitItems(ctx, f.db, f.groupID)
	if err != nil || len(items) != 0 {
		t.Fatalf("ListHeadCommitItems = %v, %v; want none", items, err)
	}
	counts, err := store.CountSubBlueprintsInHead(ctx, f.db, []int64{f.groupID})
	if err != nil || len(counts) != 0 {
		t.Fatalf("CountSubBlueprintsInHead = %v, %v; want empty map", counts, err)
	}
}

func TestHeadCommitItemsAndSubBlueprintCountsFollowTheHead(t *testing.T) {
	f := seedCommits(t)
	ctx := context.Background()
	wel := newSub(t, f.db, f.groupID, "k77xq1")
	wv := newVersion(t, f.db, f.groupID, wel, 1)
	_, c2items, err := store.GetCommit(ctx, f.db, f.groupID, f.c2)
	if err != nil {
		t.Fatal(err)
	}
	c3 := newCommit(t, f.db, f.groupID, store.CommitKindNormal, "c3", &f.c2,
		item{c2items[0].BlueprintID, c2items[0].VersionID, "主蓝图"},
		item{c2items[1].BlueprintID, c2items[1].VersionID, "广告检测"},
		item{wel, wv, "欢迎"})
	if ok, err := store.AdvanceHead(f.db, f.groupID, nil, f.c1); err != nil || !ok {
		t.Fatalf("AdvanceHead: %v %v", ok, err)
	}
	never := newGroup(t, f.db, -1002)

	counts, err := store.CountSubBlueprintsInHead(ctx, f.db, []int64{f.groupID, never})
	if err != nil {
		t.Fatal(err)
	}
	if counts[f.groupID] != 0 {
		t.Fatalf("sub blueprints with head c1 (main only) = %d, want 0", counts[f.groupID])
	}
	if _, ok := counts[never]; ok {
		t.Fatalf("group that never committed is in %v, want absent", counts)
	}

	if ok, err := store.AdvanceHead(f.db, f.groupID, &f.c1, c3); err != nil || !ok {
		t.Fatalf("AdvanceHead: %v %v", ok, err)
	}
	items, err := store.ListHeadCommitItems(ctx, f.db, f.groupID)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.Name
	}
	if want := []string{"主蓝图", "广告检测", "欢迎"}; !slices.Equal(names, want) {
		t.Fatalf("head commit items = %v, want %v", names, want)
	}
	counts, err = store.CountSubBlueprintsInHead(ctx, f.db, []int64{f.groupID, never})
	if err != nil {
		t.Fatal(err)
	}
	if counts[f.groupID] != 2 {
		t.Fatalf("sub blueprints in head c3 = %d, want 2 (main not counted)", counts[f.groupID])
	}
	if _, ok := counts[never]; ok {
		t.Fatalf("group that never committed is in %v, want absent", counts)
	}
}
