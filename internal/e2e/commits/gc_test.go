//go:build integration

package commits_test

import (
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

const day = 24 * time.Hour

// gcCounts is the answer of both the preview (what would go) and the run (what went) of commit GC.
type gcCounts struct {
	Commits  int `json:"commits"`
	Versions int `json:"versions"`
}

func (f *fixture) previewGC(t *testing.T, c *testutil.Client, groupID int64) gcCounts {
	t.Helper()
	return testutil.Do[gcCounts](t, c, http.MethodGet, testutil.GroupPath(groupID, "blueprint-gc"), nil, http.StatusOK)
}

func (f *fixture) runGC(t *testing.T, c *testutil.Client, groupID int64) gcCounts {
	t.Helper()
	return testutil.Do[gcCounts](t, c, http.MethodPost, testutil.GroupPath(groupID, "blueprint-gc"), nil, http.StatusOK)
}

// C27: a commit superseded more than 7 days ago goes, with the versions only it used; one superseded
// exactly 7 days or 6 days ago stays, and so do versions a kept commit still uses.
func TestC27_GCDeletesCommitsSupersededOverSevenDaysAgo(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(recordChain()).WithSub(adSub()), "").Commit.ID
	mainID, adID := bp.MainID(t, f, gid), bp.BlueprintID(t, f, gid, adKey)
	f.Clock.Set(t0.Add(2 * day))
	c2 := f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	f.Clock.Set(t0.Add(3 * day))
	c3 := f.commitMain(t, &c2, bp.Chain(bp.Message, bp.Record().Ref("r3")))
	f.Clock.Set(t0.Add(4 * day))
	c4 := f.commitMain(t, &c3, bp.Chain(bp.Message, bp.Record().Ref("r4")))
	v2, v3, v4, vAd := f.VersionOf(t, gid, mainID, 2), f.VersionOf(t, gid, mainID, 3), f.VersionOf(t, gid, mainID, 4), f.VersionOf(t, gid, adID, 1)
	blueprints := f.BlueprintRows(t, gid)

	// c1 was superseded 8 days ago, c2 exactly 7, c3 6; c4 is the head.
	f.Clock.Set(t0.Add(10 * day))
	testutil.Eq(t, "preview", f.previewGC(t, f.Owner, gid), gcCounts{Commits: 1, Versions: 1})
	testutil.Eq(t, "database after the preview", len(f.CommitRows(t, gid)), 4)
	testutil.Eq(t, "run", f.runGC(t, f.Owner, gid), gcCounts{Commits: 1, Versions: 1})

	testutil.Eq(t, "commit rows", f.CommitRows(t, gid), []testutil.CommitRow{
		{ID: c2, Parent: c1, Kind: "normal", By: ownerID, Created: "2027-01-01T08:00:00Z", Superseded: "2027-01-02T08:00:00Z", Folders: `[]`, Wired: `["message"]`},
		{ID: c3, Parent: c2, Kind: "normal", By: ownerID, Created: "2027-01-02T08:00:00Z", Superseded: "2027-01-03T08:00:00Z", Folders: `[]`, Wired: `["message"]`},
		{ID: c4, Parent: c3, Kind: "normal", By: ownerID, Created: "2027-01-03T08:00:00Z", Folders: `[]`, Wired: `["message"]`},
	})
	testutil.Eq(t, "version rows", f.VersionRows(t, gid), []testutil.VersionRow{
		{ID: vAd, Blueprint: adID, Version: 1, SavedBy: ownerID, SavedAt: "2026-12-30T08:00:00Z"},
		{ID: v2, Blueprint: mainID, Version: 2, SavedBy: ownerID, SavedAt: "2027-01-01T08:00:00Z"},
		{ID: v3, Blueprint: mainID, Version: 3, SavedBy: ownerID, SavedAt: "2027-01-02T08:00:00Z"},
		{ID: v4, Blueprint: mainID, Version: 4, SavedBy: ownerID, SavedAt: "2027-01-03T08:00:00Z"},
	})
	testutil.Eq(t, "blueprint rows", f.BlueprintRows(t, gid), blueprints)
	testutil.Eq(t, "head", f.HeadCommitID(t, gid), c4)

	testutil.Eq(t, "preview after the run", f.previewGC(t, f.Owner, gid), gcCounts{})
	testutil.Eq(t, "second run", f.runGC(t, f.Owner, gid), gcCounts{})

	f.Clock.Set(t0.Add(10*day + time.Second))
	testutil.Eq(t, "preview a second past c2's 7 days", f.previewGC(t, f.Owner, gid), gcCounts{Commits: 1, Versions: 1})
}

// C28: an execution record pins the commit it ran on, and with it its versions, however long ago it
// was superseded; once the record is deleted the next run takes the commit.
func TestC28_GCKeepsACommitAnExecutionRecordPointsAt(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	recs := f.say(t, "第一条", 1)
	testutil.Eq(t, "record commit", recs[0].CommitID, c1)
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	f.Clock.Set(t0.Add(time.Minute + 8*day))
	before := f.CommitState(t, gid)

	testutil.Eq(t, "preview with the record", f.previewGC(t, f.Owner, gid), gcCounts{})
	testutil.Eq(t, "run with the record", f.runGC(t, f.Owner, gid), gcCounts{})
	testutil.Eq(t, "database with the record", f.CommitState(t, gid), before)

	var del struct {
		Deleted int `json:"deleted"`
	}
	f.Owner.Post(t, f.path("records", "delete"), map[string]any{"ids": []int64{recs[0].ID}}).MustStatus(t, http.StatusOK).JSON(t, &del)
	testutil.Eq(t, "records deleted", del.Deleted, 1)
	testutil.Eq(t, "preview without the record", f.previewGC(t, f.Owner, gid), gcCounts{Commits: 1, Versions: 1})
	testutil.Eq(t, "run without the record", f.runGC(t, f.Owner, gid), gcCounts{Commits: 1, Versions: 1})
	rows := f.CommitRows(t, gid)
	testutil.Eq(t, "commits left", []int64{rows[0].ID}, []int64{c2})
}

// The head is never superseded, so no amount of time removes it; once a newer commit replaces it,
// its 7 days start.
func TestGCNeverDeletesTheHead(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(30 * day))
	before := f.CommitState(t, gid)
	testutil.Eq(t, "preview of a 30-day-old head", f.previewGC(t, f.Owner, gid), gcCounts{})
	testutil.Eq(t, "run on a 30-day-old head", f.runGC(t, f.Owner, gid), gcCounts{})
	testutil.Eq(t, "database", f.CommitState(t, gid), before)

	f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	f.Clock.Set(t0.Add(36 * day))
	testutil.Eq(t, "preview 6 days after it was replaced", f.previewGC(t, f.Owner, gid), gcCounts{})
	f.Clock.Set(t0.Add(38 * day))
	testutil.Eq(t, "preview 8 days after it was replaced", f.previewGC(t, f.Owner, gid), gcCounts{Commits: 1, Versions: 1})
}

// traceKeys reports which of a blueprint's temporary execution log keys exist: its index, its failed
// index and the body of traceID.
func (f *fixture) traceKeys(t *testing.T, blueprintID int64, traceID string) []bool {
	t.Helper()
	out := []bool{}
	for _, k := range []string{kv.BlueprintTracesKey(blueprintID), kv.BlueprintFailedTracesKey(blueprintID), kv.TraceKey(traceID)} {
		n, err := f.Valkey.Exists(t.Context(), k).Result()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, n == 1)
	}
	return out
}

// A sub blueprint no commit names any more goes with the last commit that named it, together with
// its temporary execution logs; a sub blueprint the head still has keeps its row and logs.
func TestGCDeletesSubBlueprintsNoCommitUsesWithTheirLogs(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(recordChain()).WithSub(adSub()).WithSub(spamSub()), "").Commit.ID
	mainID, adID, spamID := bp.MainID(t, f, gid), bp.BlueprintID(t, f, gid, adKey), bp.BlueprintID(t, f, gid, spamKey)
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithDeleted(adKey), "").Commit.ID

	kvs := kv.NewStore(f.Valkey)
	adTrace, spamTrace := "task1-"+strconv.FormatInt(adID, 10), "task2-"+strconv.FormatInt(spamID, 10)
	for _, tr := range []struct {
		id    int64
		trace string
	}{{adID, adTrace}, {spamID, spamTrace}} {
		if err := kvs.PutTrace(t.Context(), tr.id, tr.trace, []byte(`{}`), time.Now(), day, 10, true); err != nil {
			t.Fatal(err)
		}
	}
	testutil.Eq(t, "adchk log keys before", f.traceKeys(t, adID, adTrace), []bool{true, true, true})

	f.Clock.Set(t0.Add(time.Minute + 6*day))
	testutil.Eq(t, "run at 6 days", f.runGC(t, f.Owner, gid), gcCounts{})
	testutil.Eq(t, "adchk log keys at 6 days", f.traceKeys(t, adID, adTrace), []bool{true, true, true})
	testutil.Eq(t, "blueprints at 6 days", len(f.BlueprintRows(t, gid)), 3)

	f.Clock.Set(t0.Add(time.Minute + 8*day))
	testutil.Eq(t, "run at 8 days", f.runGC(t, f.Owner, gid), gcCounts{Commits: 1, Versions: 1})
	testutil.Eq(t, "blueprint rows", byKey(f.BlueprintRows(t, gid)), []testutil.BlueprintRow{
		{ID: mainID, Key: "main", IsMain: "true", NextVersion: 2, Description: "", CreatedBy: ownerID},
		{ID: spamID, Key: spamKey, IsMain: "null", NextVersion: 2, Description: "", CreatedBy: ownerID},
	})
	testutil.Eq(t, "adchk log keys", f.traceKeys(t, adID, adTrace), []bool{false, false, false})
	testutil.Eq(t, "spamchk log keys", f.traceKeys(t, spamID, spamTrace), []bool{true, true, true})
	testutil.Eq(t, "head", f.HeadCommitID(t, gid), c2)
}

// Retention runs commit GC for every group on every round, also when it deleted no execution record.
func TestRetentionSweepRunsGCEveryRound(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))

	f.Clock.Set(t0.Add(time.Minute + 6*day))
	if err := f.Retention.Sweep(t.Context()); err != nil {
		t.Fatalf("Sweep at 6 days: %v", err)
	}
	testutil.Eq(t, "commits after a sweep at 6 days", len(f.CommitRows(t, gid)), 2)

	f.Clock.Set(t0.Add(time.Minute + 8*day))
	if err := f.Retention.Sweep(t.Context()); err != nil {
		t.Fatalf("Sweep at 8 days: %v", err)
	}
	rows := f.CommitRows(t, gid)
	testutil.Eq(t, "commits after a sweep at 8 days", []int64{rows[0].ID}, []int64{c2})
	testutil.Eq(t, "versions after a sweep at 8 days", len(f.VersionRows(t, gid)), 1)
}

// Cleaning up is the owner's (group.blueprints.gc): an admin sees the group but may not (403), members
// and strangers do not see it (404); nothing is deleted on a refusal.
func TestGCIsTheOwners(t *testing.T) {
	// Not parallel: the subtests must run in order between the steps around them, which they would not
	// as parallel subtests, and tparallel wants a parallel test's subtests parallel too.
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	f.Clock.Set(t0.Add(time.Minute + 8*day))
	before := f.CommitState(t, gid)

	for _, c := range []struct {
		name string
		cl   *testutil.Client
		want int
	}{
		{"admin", f.Admin, http.StatusForbidden},
		{"member", f.Member, http.StatusNotFound},
		{"stranger", f.Login(t, strangerID), http.StatusNotFound},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.cl.Get(t, f.path("blueprint-gc")).MustStatus(t, c.want)
			c.cl.Post(t, f.path("blueprint-gc"), nil).MustStatus(t, c.want)
			testutil.Eq(t, "database", f.CommitState(t, gid), before)
		})
	}
	testutil.Eq(t, "owner's run", f.runGC(t, f.Owner, gid), gcCounts{Commits: 1, Versions: 1})
}

type rootGCPreview struct {
	Groups   int `json:"groups"`
	Commits  int `json:"commits"`
	Versions int `json:"versions"`
}

type rootGCResult struct {
	GroupID  int64   `json:"group_id"`
	Title    string  `json:"title"`
	Commits  int     `json:"commits"`
	Versions int     `json:"versions"`
	Error    *string `json:"error"`
}

// Root previews and runs GC over every group with something to clean up; a group with nothing old
// enough is not counted or listed.
func TestRootGCCoversEveryGroup(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	quiet := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	for _, gid := range []int64{f.Group.ID, other.ID} {
		f.Clock.Set(t0)
		c1 := mustCommitIn(t, f, gid, bp.Body(nil).WithMain(recordChain()))
		f.Clock.Set(t0.Add(time.Minute))
		mustCommitIn(t, f, gid, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))))
	}
	f.Clock.Set(t0)
	mustCommitIn(t, f, quiet.ID, bp.Body(nil).WithMain(recordChain()))
	f.Clock.Set(t0.Add(time.Minute + 8*day))
	root := f.Root(t)

	testutil.Eq(t, "root preview", testutil.Do[rootGCPreview](t, root, http.MethodGet, "/api/root/blueprint-gc", nil, http.StatusOK),
		rootGCPreview{Groups: 2, Commits: 2, Versions: 2})
	run := testutil.Do[struct {
		Results []rootGCResult `json:"results"`
	}](t, root, http.MethodPost, "/api/root/blueprint-gc", nil, http.StatusOK).Results
	slices.SortFunc(run, func(a, b rootGCResult) int { return int(a.GroupID - b.GroupID) })
	testutil.Eq(t, "root run", run, []rootGCResult{
		{GroupID: f.Group.ID, Title: groupTitle(t, f, f.Group.ID), Commits: 1, Versions: 1},
		{GroupID: other.ID, Title: groupTitle(t, f, other.ID), Commits: 1, Versions: 1},
	})
	testutil.Eq(t, "commits left", []int{len(f.CommitRows(t, f.Group.ID)), len(f.CommitRows(t, other.ID)), len(f.CommitRows(t, quiet.ID))}, []int{1, 1, 1})
	testutil.Eq(t, "root preview after the run", testutil.Do[rootGCPreview](t, root, http.MethodGet, "/api/root/blueprint-gc", nil, http.StatusOK), rootGCPreview{})
	f.Owner.Get(t, "/api/root/blueprint-gc").MustStatus(t, http.StatusNotFound)
}

func groupTitle(t *testing.T, f *fixture, groupID int64) string {
	t.Helper()
	var g store.Group
	if err := f.DB.Take(&g, groupID).Error; err != nil {
		t.Fatal(err)
	}
	return g.Title
}
