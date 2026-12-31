//go:build integration

package commits_test

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

const (
	adKey      = "adchk"
	spamKey    = "spamchk"
	strangerID = int64(77)
)

// adSub is a sub blueprint on the message event with one node, x1.
func adSub() bp.Blueprint {
	return bp.Sub(adKey, bp.Message).Name("广告检测").Chain(bp.AddLabels("spam").Ref("x1"))
}

func spamSub() bp.Blueprint {
	return bp.Sub(spamKey, bp.Message).Name("刷屏检测").Chain(bp.AddLabels("flood").Ref("x1"))
}

// callMain is message → call1 (adchk) → r1.
func callMain() blueprint.Graph {
	return bp.Chain(bp.Message, bp.Call(adKey), bp.Record().Ref("r1"))
}

// bypassRow is a blueprint_bypasses row; At is RFC 3339 in UTC.
type bypassRow struct {
	Node   string
	Callee int64
	By     int64
	At     string
}

func (f *fixture) bypassRows(t *testing.T, groupID int64) []bypassRow {
	t.Helper()
	var rs []store.BlueprintBypass
	if err := f.DB.Where("group_id = ?", groupID).Order("node_id").Find(&rs).Error; err != nil {
		t.Fatal(err)
	}
	out := make([]bypassRow, len(rs))
	for i, r := range rs {
		out[i] = bypassRow{Node: r.NodeID, Callee: r.CalleeBlueprintID, By: r.SetBy, At: r.SetAt.UTC().Format(time.RFC3339Nano)}
	}
	return out
}

// The bypass request and its 200 answer have the shape of PUT main-blueprint/disabled's.
type bypassBody struct {
	Bypass bool `json:"bypass"`
}

func (f *fixture) bypassIn(t *testing.T, c *testutil.Client, groupID int64, nodeID string, on bool) *testutil.Resp {
	t.Helper()
	return c.Put(t, testutil.GroupPath(groupID, "main-blueprint", "nodes", nodeID, "bypass"), bypassBody{Bypass: on})
}

func (f *fixture) bypass(t *testing.T, c *testutil.Client, nodeID string, on bool) *testutil.Resp {
	t.Helper()
	return f.bypassIn(t, c, f.Group.ID, nodeID, on)
}

// mustBypass requires 200 and an answer echoing on.
func (f *fixture) mustBypass(t *testing.T, c *testutil.Client, nodeID string, on bool) {
	t.Helper()
	var b bypassBody
	f.bypass(t, c, nodeID, on).MustStatus(t, http.StatusOK).JSON(t, &b)
	testutil.Eq(t, "PUT bypass answer for "+nodeID, b, bypassBody{Bypass: on})
}

type bypassList struct {
	Bypasses []string `json:"bypasses"`
}

func (f *fixture) listedBypasses(t *testing.T, c *testutil.Client) []string {
	t.Helper()
	return testutil.Do[bypassList](t, c, http.MethodGet, f.path("blueprints"), nil, http.StatusOK).Bypasses
}

// commitAd commits callMain with adSub as the group's first commit, over HTTP.
func (f *fixture) commitAd(t *testing.T) int64 {
	t.Helper()
	return f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(callMain()).WithSub(adSub()), "").Commit.ID
}

// Turning bypass on and off writes and deletes the bypass row, which records the sub blueprint the
// node calls, and nothing a commit writes: no commit, the same head, no version.
func TestBypassSwitchWritesNoCommit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	f.commitAd(t)
	adID := bp.BlueprintID(t, f, gid, adKey)
	before := f.CommitState(t, gid)
	testutil.Eq(t, "commits before", len(before.Commits), 1)
	testutil.Eq(t, "versions before", len(before.Versions), 2)
	testutil.Eq(t, "bypass rows before", f.bypassRows(t, gid), []bypassRow{})
	testutil.Eq(t, "listed before", f.listedBypasses(t, f.Owner), []string{})

	f.Clock.Set(t0.Add(time.Minute))
	f.mustBypass(t, f.Owner, "call1", true)
	testutil.Eq(t, "bypass rows after turning on", f.bypassRows(t, gid), []bypassRow{
		{Node: "call1", Callee: adID, By: ownerID, At: "2026-12-30T08:01:00Z"},
	})
	testutil.Eq(t, "listed after turning on", f.listedBypasses(t, f.Admin), []string{"call1"})
	testutil.Eq(t, "commit state after turning on", f.CommitState(t, gid), before)

	f.Clock.Set(t0.Add(2 * time.Minute))
	f.mustBypass(t, f.Admin, "call1", false)
	testutil.Eq(t, "bypass rows after turning off", f.bypassRows(t, gid), []bypassRow{})
	testutil.Eq(t, "listed after turning off", f.listedBypasses(t, f.Owner), []string{})
	testutil.Eq(t, "commit state after turning off", f.CommitState(t, gid), before)

	// Off when already off: the state machine of data-model §5.3 has nothing to delete.
	f.mustBypass(t, f.Admin, "call1", false)
	testutil.Eq(t, "bypass rows after turning off again", f.bypassRows(t, gid), []bypassRow{})
	testutil.Eq(t, "commit state after turning off again", f.CommitState(t, gid), before)
}

// H7: a node that is not in the head commit's main blueprint cannot be bypassed, on or off.
func TestH7_BypassNodeNotInHeadIsNotFound(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitAd(t)
	f.Clock.Set(t0.Add(time.Minute))
	// call1 is in c1 only; the head calls the same sub blueprint from call2.
	g2 := bp.Chain(bp.Message, bp.Call(adKey).Ref("call2"), bp.Record().Ref("r1"))
	f.mustCommit(t, f.Owner, bp.Body(&c1).WithMain(g2), "")
	adID := bp.BlueprintID(t, f, gid, adKey)

	f.Clock.Set(t0.Add(2 * time.Minute))
	f.mustBypass(t, f.Owner, "call2", true)
	want := []bypassRow{{Node: "call2", Callee: adID, By: ownerID, At: "2026-12-30T08:02:00Z"}}
	testutil.Eq(t, "bypass rows with call2 on", f.bypassRows(t, gid), want)
	before := f.CommitState(t, gid)

	for _, c := range []struct {
		name string
		node string
	}{
		{"node of an older commit", "call1"},
		{"node only in the sub blueprint", "x1"},
		{"start node of the sub blueprint", bp.StartID},
		{"no such node", "ghost1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, on := range []bool{true, false} {
				f.bypass(t, f.Owner, c.node, on).MustStatus(t, http.StatusNotFound)
				testutil.Eq(t, "bypass rows", f.bypassRows(t, gid), want)
				testutil.Eq(t, "listed", f.listedBypasses(t, f.Owner), []string{"call2"})
				testutil.Eq(t, "commit state", f.CommitState(t, gid), before)
			}
		})
	}
}

// H7 before the first commit: nothing can be bypassed, even a node ID another group's head has.
func TestH7_BypassBeforeTheFirstCommitIsNotFound(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	mustCommitIn(t, f, other.ID, bp.Body(nil).WithMain(callMain()).WithSub(adSub()))
	otherAd := bp.BlueprintID(t, f, other.ID, adKey)

	f.bypassIn(t, f.Owner, gid, "call1", true).MustStatus(t, http.StatusNotFound)
	testutil.Eq(t, "bypass rows", f.bypassRows(t, gid), []bypassRow{})
	testutil.Eq(t, "head", f.HeadCommitID(t, gid), int64(0))
	testutil.Eq(t, "other group's bypass rows", f.bypassRows(t, other.ID), []bypassRow{})

	f.bypassIn(t, f.Owner, other.ID, "call1", true).MustStatus(t, http.StatusOK)
	testutil.Eq(t, "other group's bypass rows after turning on there", f.bypassRows(t, other.ID), []bypassRow{
		{Node: "call1", Callee: otherAd, By: ownerID, At: "2026-12-30T08:00:00Z"},
	})
	testutil.Eq(t, "bypass rows after the other group turned on", f.bypassRows(t, gid), []bypassRow{})
}

// Only call nodes have a bypass switch (FR-036). Read here: a node of the head's main blueprint
// that is not a call node is answered like a missing one, 404, as the contract lists no other
// failure for this operation.
func TestBypassOnANodeThatCallsNothingIsNotFound(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	f.commitAd(t)
	before := f.CommitState(t, gid)

	for _, node := range []string{"r1", blueprint.SourceNodeID(bp.Message)} {
		t.Run(node, func(t *testing.T) {
			f.bypass(t, f.Owner, node, true).MustStatus(t, http.StatusNotFound)
			testutil.Eq(t, "bypass rows", f.bypassRows(t, gid), []bypassRow{})
			testutil.Eq(t, "commit state", f.CommitState(t, gid), before)
		})
	}

	f.mustBypass(t, f.Owner, "call1", true)
	testutil.Eq(t, "bypassed call node", f.listedBypasses(t, f.Owner), []string{"call1"})
}

// H6, the bypass part: members and strangers cannot see the group, so they get 404 like every group
// operation (tasks.md says 403; the project-wide rule is 404), and the row stays as it was.
func TestBypassByNonManagerIsNotFound(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	f.commitAd(t)
	adID := bp.BlueprintID(t, f, gid, adKey)
	before := f.CommitState(t, gid)
	others := []struct {
		name string
		cl   *testutil.Client
	}{{"member", f.Member}, {"stranger", f.Login(t, strangerID)}}

	for _, c := range others {
		t.Run(c.name+" turns on", func(t *testing.T) {
			f.bypass(t, c.cl, "call1", true).MustStatus(t, http.StatusNotFound)
			testutil.Eq(t, "bypass rows", f.bypassRows(t, gid), []bypassRow{})
			testutil.Eq(t, "commit state", f.CommitState(t, gid), before)
		})
	}

	f.Clock.Set(t0.Add(time.Minute))
	f.mustBypass(t, f.Admin, "call1", true)
	want := []bypassRow{{Node: "call1", Callee: adID, By: adminID, At: "2026-12-30T08:01:00Z"}}
	testutil.Eq(t, "bypass rows after the admin turned on", f.bypassRows(t, gid), want)

	for _, c := range others {
		t.Run(c.name+" turns off", func(t *testing.T) {
			f.bypass(t, c.cl, "call1", false).MustStatus(t, http.StatusNotFound)
			testutil.Eq(t, "bypass rows", f.bypassRows(t, gid), want)
			testutil.Eq(t, "commit state", f.CommitState(t, gid), before)
		})
	}
}

// C29: a commit deletes the bypass rows of nodes its main blueprint no longer has and keeps the
// others untouched, also when the main blueprint is not in the workspace at all.
func TestC29_CommitDroppingTheNodeDeletesItsBypass(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	g1 := bp.Chain(bp.Message, bp.Call(adKey), bp.Call(adKey), bp.Record().Ref("r1"))
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(g1).WithSub(adSub()), "").Commit.ID
	adID := bp.BlueprintID(t, f, gid, adKey)

	f.Clock.Set(t0.Add(time.Minute))
	f.mustBypass(t, f.Owner, "call1", true)
	f.Clock.Set(t0.Add(2 * time.Minute))
	f.mustBypass(t, f.Admin, "call2", true)
	both := []bypassRow{
		{Node: "call1", Callee: adID, By: ownerID, At: "2026-12-30T08:01:00Z"},
		{Node: "call2", Callee: adID, By: adminID, At: "2026-12-30T08:02:00Z"},
	}
	testutil.Eq(t, "bypass rows with both on", f.bypassRows(t, gid), both)

	f.Clock.Set(t0.Add(3 * time.Minute))
	changedSub := bp.Sub(adKey, bp.Message).Name("广告检测").Chain(bp.AddLabels("ad").Ref("x1"))
	c2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithSub(changedSub), "").Commit.ID
	testutil.Eq(t, "bypass rows after a commit of the sub blueprint only", f.bypassRows(t, gid), both)

	f.Clock.Set(t0.Add(4 * time.Minute))
	g3 := bp.Main(bp.On(bp.Message, bp.Call(adKey), bp.Call(adKey), bp.Record().Ref("r1")), bp.On(bp.MemberJoin, bp.Record().Ref("r2")))
	c3 := f.mustCommit(t, f.Owner, bp.Body(&c2).WithMain(g3), "").Commit.ID
	testutil.Eq(t, "bypass rows after a commit keeping both nodes", f.bypassRows(t, gid), both)

	f.Clock.Set(t0.Add(5 * time.Minute))
	g4 := bp.Chain(bp.Message, bp.Call(adKey).Ref("call2"), bp.Record().Ref("r1"))
	f.mustCommit(t, f.Owner, bp.Body(&c3).WithMain(g4), "")
	testutil.Eq(t, "bypass rows after the commit dropping call1", f.bypassRows(t, gid), []bypassRow{
		{Node: "call2", Callee: adID, By: adminID, At: "2026-12-30T08:02:00Z"},
	})
	testutil.Eq(t, "listed after the commit dropping call1", f.listedBypasses(t, f.Owner), []string{"call2"})
	f.bypass(t, f.Owner, "call1", true).MustStatus(t, http.StatusNotFound)
}

// A commit that keeps the node but makes it call another sub blueprint leaves its row as it was:
// C29 deletes only rows of nodes the new commit lacks, and E9 has the stale row take no effect.
// Read here: listBlueprints lists only bypasses that take effect, so the node is not listed until it
// is bypassed again, which records the new callee.
func TestBypassRowOfANodeNowCallingAnotherSubStays(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(callMain()).WithSub(adSub()).WithSub(spamSub()), "").Commit.ID
	adID := bp.BlueprintID(t, f, gid, adKey)
	spamID := bp.BlueprintID(t, f, gid, spamKey)

	f.Clock.Set(t0.Add(time.Minute))
	f.mustBypass(t, f.Owner, "call1", true)
	stale := []bypassRow{{Node: "call1", Callee: adID, By: ownerID, At: "2026-12-30T08:01:00Z"}}
	testutil.Eq(t, "bypass rows calling adchk", f.bypassRows(t, gid), stale)
	testutil.Eq(t, "listed calling adchk", f.listedBypasses(t, f.Owner), []string{"call1"})

	f.Clock.Set(t0.Add(2 * time.Minute))
	g2 := bp.Chain(bp.Message, bp.Call(spamKey).Ref("call1"), bp.Record().Ref("r1"))
	f.mustCommit(t, f.Owner, bp.Body(&c1).WithMain(g2), "")
	testutil.Eq(t, "bypass rows after call1 calls spamchk", f.bypassRows(t, gid), stale)
	testutil.Eq(t, "listed after call1 calls spamchk", f.listedBypasses(t, f.Owner), []string{})

	f.Clock.Set(t0.Add(3 * time.Minute))
	f.mustBypass(t, f.Admin, "call1", true)
	testutil.Eq(t, "bypass rows after bypassing again", f.bypassRows(t, gid), []bypassRow{
		{Node: "call1", Callee: spamID, By: adminID, At: "2026-12-30T08:03:00Z"},
	})
	testutil.Eq(t, "listed after bypassing again", f.listedBypasses(t, f.Owner), []string{"call1"})
}

// versionOf is the ID of blueprint's only version row in the group.
func versionOf(t *testing.T, f *fixture, groupID, blueprintID int64) int64 {
	t.Helper()
	var ids []int64
	for _, v := range f.Versions(t, groupID) {
		if v.BlueprintID == blueprintID {
			ids = append(ids, v.ID)
		}
	}
	if len(ids) != 1 {
		t.Fatalf("blueprint %d has versions %v, want exactly one", blueprintID, ids)
	}
	return ids[0]
}

func byCommitAndName(rs []testutil.ItemRow) []testutil.ItemRow {
	out := slices.Clone(rs)
	slices.SortFunc(out, func(a, b testutil.ItemRow) int {
		return cmp.Or(cmp.Compare(a.Commit, b.Commit), strings.Compare(a.Name, b.Name))
	})
	return out
}

func byKey(rs []testutil.BlueprintRow) []testutil.BlueprintRow {
	out := slices.Clone(rs)
	slices.SortFunc(out, func(a, b testutil.BlueprintRow) int { return strings.Compare(a.Key, b.Key) })
	return out
}
