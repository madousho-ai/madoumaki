//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil/testdb"
)

// data-model §5.2, at the query level: a commit goes when it is not the head, was superseded
// strictly before the cutoff and no execution record points at it; then the versions and sub
// blueprints no commit uses any more. The service level (7 days from the clock, the trace keys) is
// covered by internal/e2e/commits/gc_test.go.

var cutoff = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

func supersede(t *testing.T, db *gorm.DB, groupID, commitID int64, at time.Time) {
	t.Helper()
	if err := store.MarkSuperseded(context.Background(), db, groupID, commitID, at); err != nil {
		t.Fatalf("mark %d superseded: %v", commitID, err)
	}
}

func setHead(t *testing.T, db *gorm.DB, groupID, commitID int64) {
	t.Helper()
	if ok, err := store.AdvanceHead(db, groupID, head(t, db, groupID), commitID); err != nil || !ok {
		t.Fatalf("advance head to %d: ok=%v err=%v", commitID, ok, err)
	}
}

func ids(t *testing.T, db *gorm.DB, table string, groupID int64) []int64 {
	t.Helper()
	var out []int64
	if err := db.Table(table).Where("group_id = ?", groupID).Order("id").Pluck("id", &out).Error; err != nil {
		t.Fatalf("ids of %s: %v", table, err)
	}
	return out
}

type gcFixture struct {
	db                       *gorm.DB
	g, other                 int64
	main, gone, kept         int64
	early, edge, pinned, h   int64
	vEarly, vShared, vUnused int64
	vGone, vKept, vHead      int64
	otherEarly               int64
}

// seedGC writes, in group g, commits that differ only in what keeps them:
//
//	early:  superseded 1s before the cutoff — collectable; the only user of vEarly and of sub "gone"
//	edge:   superseded exactly at the cutoff — kept
//	pinned: superseded an hour before the cutoff, an execution record points at it — kept
//	h:      the head, marked superseded long ago as well — kept
//
// vShared is used by early and edge; vUnused by no commit. Group other has one collectable commit.
func seedGC(t *testing.T) gcFixture {
	t.Helper()
	db := testdb.Open(t)
	f := gcFixture{db: db, g: newGroup(t, db, -1001), other: newGroup(t, db, -1002)}
	f.main = newMain(t, db, f.g)
	f.gone, f.kept = newSub(t, db, f.g, "gone"), newSub(t, db, f.g, "kept")
	f.vEarly, f.vShared, f.vHead = newVersion(t, db, f.g, f.main, 1), newVersion(t, db, f.g, f.main, 2), newVersion(t, db, f.g, f.main, 3)
	f.vUnused = newVersion(t, db, f.g, f.main, 4)
	f.vGone, f.vKept = newVersion(t, db, f.g, f.gone, 1), newVersion(t, db, f.g, f.kept, 1)

	f.early = newCommit(t, db, f.g, store.CommitKindNormal, "early", nil, item{f.main, f.vEarly, "主蓝图"}, item{f.gone, f.vGone, "旧"})
	f.edge = newCommit(t, db, f.g, store.CommitKindNormal, "edge", &f.early, item{f.main, f.vShared, "主蓝图"}, item{f.kept, f.vKept, "留"})
	f.pinned = newCommit(t, db, f.g, store.CommitKindNormal, "pinned", &f.edge, item{f.main, f.vShared, "主蓝图"}, item{f.kept, f.vKept, "留"})
	f.h = newCommit(t, db, f.g, store.CommitKindNormal, "head", &f.pinned, item{f.main, f.vHead, "主蓝图"})
	supersede(t, db, f.g, f.early, cutoff.Add(-time.Second))
	supersede(t, db, f.g, f.edge, cutoff)
	supersede(t, db, f.g, f.pinned, cutoff.Add(-time.Hour))
	supersede(t, db, f.g, f.h, cutoff.Add(-30*24*time.Hour))
	setHead(t, db, f.g, f.h)
	newRecord(t, db, f.g, f.pinned, "task-pinned")

	om := newMain(t, db, f.other)
	ov1, ov2 := newVersion(t, db, f.other, om, 1), newVersion(t, db, f.other, om, 2)
	f.otherEarly = newCommit(t, db, f.other, store.CommitKindNormal, "other early", nil, item{om, ov1, "主蓝图"})
	oh := newCommit(t, db, f.other, store.CommitKindNormal, "other head", &f.otherEarly, item{om, ov2, "主蓝图"})
	supersede(t, db, f.other, f.otherEarly, cutoff.Add(-time.Second))
	setHead(t, db, f.other, oh)
	return f
}

func TestGCCountsOnlyCommitsSupersededBeforeTheCutoffThatNothingKeeps(t *testing.T) {
	f := seedGC(t)
	ctx := context.Background()
	n, err := store.CountGCCommits(ctx, f.db, f.g, cutoff)
	if err != nil || n != 1 {
		t.Fatalf("CountGCCommits = %d, %v; want 1 (early only)", n, err)
	}
	// A microsecond, not a nanosecond: PostgreSQL's timestamptz stops at microseconds, so cutoff+1ns
	// reaches it as the cutoff itself.
	n, err = store.CountGCCommits(ctx, f.db, f.g, cutoff.Add(time.Microsecond))
	if err != nil || n != 2 {
		t.Fatalf("CountGCCommits just past the cutoff = %d, %v; want 2 (early, edge)", n, err)
	}
	// vEarly and vGone go with early; vShared stays with edge; vUnused no commit uses at all.
	v, err := store.CountGCVersions(ctx, f.db, f.g, cutoff)
	if err != nil || v != 3 {
		t.Fatalf("CountGCVersions = %d, %v; want 3 (vEarly, vGone, vUnused)", v, err)
	}
	v, err = store.CountGCVersions(ctx, f.db, f.g, cutoff.Add(time.Microsecond))
	if err != nil || v != 3 {
		t.Fatalf("CountGCVersions just past the cutoff = %d, %v; want 3: vShared is still pinned's", v, err)
	}
}

func TestGCDeletesCommitsThenUnusedVersionsThenUnusedSubBlueprints(t *testing.T) {
	f := seedGC(t)
	ctx := context.Background()
	err := f.db.Transaction(func(tx *gorm.DB) error {
		c, err := store.DeleteGCCommits(ctx, tx, f.g, cutoff)
		if err != nil || c != 1 {
			t.Fatalf("DeleteGCCommits = %d, %v; want 1", c, err)
		}
		v, err := store.DeleteUnusedVersions(ctx, tx, f.g)
		if err != nil || v != 3 {
			t.Fatalf("DeleteUnusedVersions = %d, %v; want 3 (vEarly, vGone, vUnused)", v, err)
		}
		subs, err := store.DeleteUnusedSubBlueprints(ctx, tx, f.g)
		if err != nil || !slices.Equal(subs, []int64{f.gone}) {
			t.Fatalf("DeleteUnusedSubBlueprints = %v, %v; want [%d]", subs, err, f.gone)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		table string
		want  []int64
	}{
		{"blueprint_commits", []int64{f.edge, f.pinned, f.h}},
		{"blueprint_versions", []int64{f.vShared, f.vHead, f.vKept}},
		{"blueprints", []int64{f.main, f.kept}},
	} {
		if got := ids(t, f.db, c.table, f.g); !slices.Equal(got, c.want) {
			t.Errorf("%s left = %v, want %v", c.table, got, c.want)
		}
	}
	if got := ids(t, f.db, "blueprint_commits", f.other); len(got) != 2 {
		t.Errorf("other group's commits = %v, want both left", got)
	}
	wantHead(t, f.db, f.g, &f.h)
}

// The main blueprint is never deleted, even with no commit naming it.
func TestDeleteUnusedSubBlueprintsKeepsTheMainBlueprint(t *testing.T) {
	db := testdb.Open(t)
	g := newGroup(t, db, -1001)
	main := newMain(t, db, g)
	sub := newSub(t, db, g, "k1")
	subs, err := store.DeleteUnusedSubBlueprints(context.Background(), db, g)
	if err != nil || !slices.Equal(subs, []int64{sub}) {
		t.Fatalf("DeleteUnusedSubBlueprints = %v, %v; want [%d]", subs, err, sub)
	}
	if got := ids(t, db, "blueprints", g); !slices.Equal(got, []int64{main}) {
		t.Fatalf("blueprints left = %v, want [%d]", got, main)
	}
}

func TestListGroupsWithGCListsOnlyGroupsWithSomethingToDelete(t *testing.T) {
	f := seedGC(t)
	quiet := newGroup(t, f.db, -1003)
	qm := newMain(t, f.db, quiet)
	setHead(t, f.db, quiet, newCommit(t, f.db, quiet, store.CommitKindNormal, "only", nil, item{qm, newVersion(t, f.db, quiet, qm, 1), "主蓝图"}))
	gs, err := store.ListGroupsWithGC(context.Background(), f.db, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	got := []int64{}
	for _, g := range gs {
		got = append(got, g.ID)
	}
	if !slices.Equal(got, []int64{f.g, f.other}) {
		t.Fatalf("ListGroupsWithGC = %v, want [%d %d]", got, f.g, f.other)
	}
	if gs[0].Title != "测试群" {
		t.Fatalf("title = %q, want 测试群", gs[0].Title)
	}
}
