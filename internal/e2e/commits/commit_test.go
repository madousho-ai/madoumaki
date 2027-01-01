//go:build integration

package commits_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

func recordChain() blueprint.Graph { return bp.Chain(bp.Message, bp.Record().Ref("r1")) }

// C1
func TestC1_FirstCommitCreatesHeadAndMainRow(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID

	testutil.Eq(t, "blueprint rows before the first commit", f.BlueprintRows(t, gid), []testutil.BlueprintRow{})
	testutil.Eq(t, "head before the first commit", f.HeadCommitID(t, gid), int64(0))
	before := f.list(t)
	testutil.Eq(t, "listed head before the first commit", before.Head, (*commitRef)(nil))
	testutil.Eq(t, "listed blueprints before the first commit", before.Blueprints, []listItem{
		{ID: 0, Key: "main", IsMain: true, Name: "主蓝图", Folder: nil, Version: 0},
	})
	chk := testutil.Do[checkResult](t, f.Owner, http.MethodPost, f.path("blueprint-check"), bp.Body(nil), http.StatusOK)
	testutil.Eq(t, "check head before the first commit", chk.Head, (*commitRef)(nil))
	testutil.Eq(t, "event sources of the never-committed main blueprint", chk.Blueprints["main"].NodeEvents,
		map[string]string{"message": "message", "member_join": "member_join", "join_request": "join_request"})
	testutil.Eq(t, "errors of the never-committed main blueprint", chk.Blueprints["main"].Errors, []problem{})

	g := recordChain()
	resp := f.commit(t, f.Owner, bp.Body(nil).WithMain(g), "第一次").MustStatus(t, http.StatusCreated)
	testutil.Eq(t, "reason", resp.Reason, "")
	var r commitResult
	resp.JSON(t, &r)
	c1 := f.HeadCommitID(t, gid)
	testutil.Eq(t, "response commit", *r.Commit, commitRef{
		ID: c1, CommittedBy: actorRef{TelegramID: ownerID, DisplayName: new("User 10")}, CreatedAt: "2026-12-30T08:00:00Z", Changed: []string{"main"},
	})
	testutil.Eq(t, "turned off", r.TurnedOff, map[string][]turnedOff{})
	testutil.Eq(t, "issue keys", len(r.Issues), 1)
	testutil.Eq(t, "main errors", r.Issues["main"].Errors, []problem{})

	mainID := bp.MainID(t, f, gid)
	testutil.Eq(t, "blueprint rows", f.BlueprintRows(t, gid), []testutil.BlueprintRow{
		{ID: mainID, Key: "main", IsMain: "true", NextVersion: 2, Description: "", CreatedBy: ownerID},
	})
	vs := f.Versions(t, gid)
	testutil.Eq(t, "version rows", f.VersionRows(t, gid), []testutil.VersionRow{
		{ID: vs[0].ID, Blueprint: mainID, Version: 1, SavedBy: ownerID, SavedAt: "2026-12-30T08:00:00Z"},
	})
	testutil.Eq(t, "stored graph", graphJSON(t, []byte(vs[0].Graph)), string(bp.JSON(g)))
	testutil.Eq(t, "commit rows", f.CommitRows(t, gid), []testutil.CommitRow{
		{ID: c1, Kind: "normal", By: ownerID, Message: "第一次", Created: "2026-12-30T08:00:00Z", Folders: `[]`, Wired: `["message"]`},
	})
	testutil.Eq(t, "item rows", f.ItemRows(t, gid), []testutil.ItemRow{
		{Commit: c1, Blueprint: mainID, Version: vs[0].ID, Name: "主蓝图"},
	})

	after := f.list(t)
	testutil.Eq(t, "listed head", after.Head.ID, c1)
	testutil.Eq(t, "listed blueprints", after.Blueprints, []listItem{
		{ID: mainID, Key: "main", IsMain: true, Name: "主蓝图", Folder: nil, Version: 1},
	})
}

// C2
func TestC2_FastForwardSetsParentAndSupersedesHead(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())

	t2 := t0.Add(90 * time.Second)
	f.Clock.Set(t2)
	g2 := bp.Main(bp.On(bp.Message, bp.Record().Ref("r1")), bp.On(bp.MemberJoin, bp.Record().Ref("r2")))
	r := f.mustCommit(t, f.Admin, bp.Body(&c1).WithMain(g2), "")
	c2 := r.Commit.ID
	testutil.Eq(t, "response commit", *r.Commit, commitRef{
		ID: c2, CommittedBy: actorRef{TelegramID: adminID, DisplayName: new("User 11")}, CreatedAt: "2026-12-30T08:01:30Z", Changed: []string{"main"},
	})
	testutil.Eq(t, "head", f.HeadCommitID(t, gid), c2)

	mainID := bp.MainID(t, f, gid)
	vs := f.Versions(t, gid)
	testutil.Eq(t, "version rows", f.VersionRows(t, gid), []testutil.VersionRow{
		{ID: vs[0].ID, Blueprint: mainID, Version: 1, SavedBy: ownerID, SavedAt: "2026-12-30T08:00:00Z"},
		{ID: vs[1].ID, Blueprint: mainID, Version: 2, SavedBy: adminID, SavedAt: "2026-12-30T08:01:30Z"},
	})
	testutil.Eq(t, "commit rows", f.CommitRows(t, gid), []testutil.CommitRow{
		{ID: c1, Kind: "normal", By: ownerID, Created: "2026-12-30T08:00:00Z", Superseded: "2026-12-30T08:01:30Z", Folders: `[]`, Wired: `["message"]`},
		{ID: c2, Parent: c1, Kind: "normal", By: adminID, Created: "2026-12-30T08:01:30Z", Folders: `[]`, Wired: `["message","member_join"]`},
	})
	testutil.Eq(t, "item rows", f.ItemRows(t, gid), []testutil.ItemRow{
		{Commit: c1, Blueprint: mainID, Version: vs[0].ID, Name: "主蓝图"},
		{Commit: c2, Blueprint: mainID, Version: vs[1].ID, Name: "主蓝图"},
	})
	testutil.Eq(t, "blueprint rows", f.BlueprintRows(t, gid), []testutil.BlueprintRow{
		{ID: mainID, Key: "main", IsMain: "true", NextVersion: 3, Description: "", CreatedBy: ownerID},
	})
}

// C3
func TestC3_SameContentAsHeadWritesNothing(t *testing.T) {
	// Not parallel: the subtests must run in order between the steps around them, which they would not
	// as parallel subtests, and tparallel wants a parallel test's subtests parallel too.
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	before := f.CommitState(t, gid)

	for _, c := range []struct {
		name string
		w    bp.Workspace
	}{
		{"the head's graph sent again", bp.Body(&c1).WithMain(recordChain())},
		{"nothing sent", bp.Body(&c1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp := f.commit(t, f.Owner, c.w, "再来一次").MustStatus(t, http.StatusOK)
			testutil.Eq(t, "reason", resp.Reason, "")
			var r commitResult
			resp.JSON(t, &r)
			testutil.Eq(t, "commit", r.Commit, (*commitRef)(nil))
			testutil.Eq(t, "turned off", r.TurnedOff, map[string][]turnedOff{})
			testutil.Eq(t, "database", f.CommitState(t, gid), before)
		})
	}
	testutil.Eq(t, "superseded_at of the head", f.CommitRows(t, gid)[0].Superseded, "")
}

// C4: a commit whose main graph equals the head's points at the head's version; only a changed
// graph takes a new version. The sub blueprint rename case comes with sub blueprints (T067).
func TestC4_UnchangedGraphReusesVersion(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	mainID := bp.MainID(t, f, gid)
	v1 := f.Versions(t, gid)[0].ID

	f.Clock.Set(t0.Add(time.Minute))
	r2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithMain(recordChain()).WithFolder("f1", "反垃圾"), "")
	c2 := r2.Commit.ID
	testutil.Eq(t, "changed of the folder-only commit", r2.Commit.Changed, []string{})
	testutil.Eq(t, "version rows after the folder-only commit", f.VersionRows(t, gid), []testutil.VersionRow{
		{ID: v1, Blueprint: mainID, Version: 1, SavedBy: ownerID, SavedAt: "2026-12-30T08:00:00Z"},
	})

	t3 := t0.Add(2 * time.Minute)
	f.Clock.Set(t3)
	g3 := bp.Chain(bp.Message, bp.Record().Ref("r9"))
	c3 := f.mustCommit(t, f.Owner, bp.Body(&c2).WithMain(g3).WithFolder("f1", "反垃圾"), "").Commit.ID
	vs := f.Versions(t, gid)
	testutil.Eq(t, "version rows after the graph change", f.VersionRows(t, gid), []testutil.VersionRow{
		{ID: v1, Blueprint: mainID, Version: 1, SavedBy: ownerID, SavedAt: "2026-12-30T08:00:00Z"},
		{ID: vs[1].ID, Blueprint: mainID, Version: 2, SavedBy: ownerID, SavedAt: "2026-12-30T08:02:00Z"},
	})
	testutil.Eq(t, "stored graph of version 2", graphJSON(t, []byte(vs[1].Graph)), string(bp.JSON(g3)))
	testutil.Eq(t, "item rows", f.ItemRows(t, gid), []testutil.ItemRow{
		{Commit: c1, Blueprint: mainID, Version: v1, Name: "主蓝图"},
		{Commit: c2, Blueprint: mainID, Version: v1, Name: "主蓝图"},
		{Commit: c3, Blueprint: mainID, Version: vs[1].ID, Name: "主蓝图"},
	})
	rows := f.CommitRows(t, gid)
	testutil.Eq(t, "folders of the commits", []string{rows[0].Folders, rows[1].Folders, rows[2].Folders},
		[]string{`[]`, `[{"key":"f1","name":"反垃圾"}]`, `[{"key":"f1","name":"反垃圾"}]`})
	testutil.Eq(t, "next_version", f.BlueprintRows(t, gid)[0].NextVersion, 3)
}

// C5
func TestC5_StructuralErrorRejectsFastForward(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	before := f.CommitState(t, gid)

	dangling := recordChain()
	dangling.Edges = append(dangling.Edges, blueprint.Edge{From: "r1", Port: "out", To: "ghost"})

	dupRef := bp.Chain(bp.Message, bp.AddLabels("spam").Ref("x1"), bp.Record().Ref("x2"))
	for i := range dupRef.Nodes {
		if dupRef.Nodes[i].ID == "x2" {
			dupRef.Nodes[i].Ref = "x1"
		}
	}

	for _, c := range []struct {
		name string
		g    blueprint.Graph
		want []problem
	}{
		{"edge to a missing node", dangling, []problem{{Location: "edges/r1/out", Code: "edge_dangling"}}},
		{"two nodes with one ref", dupRef, []problem{{Location: "nodes/x2/ref", Code: "dup_ref"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			resp := f.commit(t, f.Owner, bp.Body(&c1).WithMain(c.g), "").MustReason(t, http.StatusUnprocessableEntity, "graph_invalid")
			var body graphInvalidBody
			resp.JSON(t, &body)
			testutil.Eq(t, "status in body", body.Status, http.StatusUnprocessableEntity)
			testutil.Eq(t, "blueprints with issues", len(body.Issues), 1)
			testutil.Eq(t, "main errors", body.Issues["main"].Errors, c.want)
			testutil.Eq(t, "database", f.CommitState(t, gid), before)
		})
	}
}

func TestCommitOnStaleBaseConflicts(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	f.Clock.Set(t0.Add(2 * time.Minute))
	before := f.CommitState(t, gid)

	f.commit(t, f.Owner, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r3"))), "").
		MustReason(t, http.StatusConflict, "conflict")
	testutil.Eq(t, "database", f.CommitState(t, gid), before)
}

func TestCommitOnMissingBaseIsGone(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	f.commitMain(t, nil, recordChain())
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	otherC1 := mustCommitIn(t, f, other.ID, bp.Body(nil).WithMain(recordChain()))
	f.Clock.Set(t0.Add(time.Minute))
	before := f.CommitState(t, gid)
	otherBefore := f.CommitState(t, other.ID)

	for _, c := range []struct {
		name string
		base int64
	}{
		{"no such commit", 987654321},
		{"another group's commit", otherC1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f.commit(t, f.Owner, bp.Body(&c.base).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))), "").
				MustReason(t, http.StatusGone, "base_gone")
			testutil.Eq(t, "database", f.CommitState(t, gid), before)
			testutil.Eq(t, "other group's database", f.CommitState(t, other.ID), otherBefore)
		})
	}
}

func mustCommitIn(t *testing.T, f *fixture, groupID int64, w bp.Workspace) int64 {
	t.Helper()
	var r commitResult
	f.Owner.Post(t, testutil.GroupPath(groupID, "blueprint-commits"), w.WithMessage("")).
		MustStatus(t, http.StatusCreated).JSON(t, &r)
	return r.Commit.ID
}

// A member who is not one of the group's admins cannot see the group at all, so the commit answers
// 404 like every group operation does for them (GRP-1).
func TestCommitByNonAdminWritesNothing(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	before := f.CommitState(t, gid)
	stranger := f.Login(t, 77)

	for _, c := range []struct {
		name string
		cl   *testutil.Client
	}{{"member", f.Member}, {"stranger", stranger}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f.commit(t, c.cl, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))), "").MustStatus(t, http.StatusNotFound)
			testutil.Eq(t, "database", f.CommitState(t, gid), before)
		})
	}
}

func TestGetCommitReturnsItsWholeSet(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	g1 := recordChain()
	c1 := f.commitMain(t, nil, g1)
	t2 := t0.Add(time.Minute)
	f.Clock.Set(t2)
	g2 := bp.Chain(bp.Message, bp.Record().Ref("r2"))
	c2 := f.mustCommit(t, f.Admin, bp.Body(&c1).WithMain(g2).WithFolder("f1", "反垃圾"), "").Commit.ID
	mainID := bp.MainID(t, f, gid)
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	otherC1 := mustCommitIn(t, f, other.ID, bp.Body(nil).WithMain(recordChain()))

	d1 := testutil.Do[commitDetail](t, f.Owner, http.MethodGet, f.path("blueprint-commits", idStr(c1)), nil, http.StatusOK)
	testutil.Eq(t, "commit 1", d1.Commit, commitRef{
		ID: c1, CommittedBy: actorRef{TelegramID: ownerID, DisplayName: new("User 10")}, CreatedAt: "2026-12-30T08:00:00Z", Changed: []string{"main"},
	})
	testutil.Eq(t, "commit 1 folders", d1.Folders, []folderItem{})
	testutil.Eq(t, "commit 1 blueprints", len(d1.Blueprints), 1)
	testutil.Eq(t, "commit 1 main graph", graphJSON(t, d1.Blueprints[0].Graph), string(bp.JSON(g1)))
	d1.Blueprints[0].Graph = nil
	testutil.Eq(t, "commit 1 main", d1.Blueprints[0], committedBlueprint{ID: mainID, Key: "main", IsMain: true, Name: "主蓝图", Version: 1})

	d2 := testutil.Do[commitDetail](t, f.Admin, http.MethodGet, f.path("blueprint-commits", idStr(c2)), nil, http.StatusOK)
	testutil.Eq(t, "commit 2", d2.Commit, commitRef{
		ID: c2, CommittedBy: actorRef{TelegramID: adminID, DisplayName: new("User 11")}, CreatedAt: "2026-12-30T08:01:00Z", Changed: []string{"main"},
	})
	testutil.Eq(t, "commit 2 folders", d2.Folders, []folderItem{{Key: "f1", Name: "反垃圾"}})
	testutil.Eq(t, "commit 2 blueprints", len(d2.Blueprints), 1)
	testutil.Eq(t, "commit 2 main graph", graphJSON(t, d2.Blueprints[0].Graph), string(bp.JSON(g2)))
	d2.Blueprints[0].Graph = nil
	testutil.Eq(t, "commit 2 main", d2.Blueprints[0], committedBlueprint{ID: mainID, Key: "main", IsMain: true, Name: "主蓝图", Version: 2})

	f.Owner.Get(t, f.path("blueprint-commits", idStr(otherC1))).MustStatus(t, http.StatusNotFound)
	f.Owner.Get(t, f.path("blueprint-commits", "987654321")).MustStatus(t, http.StatusNotFound)
}

func TestCommitMessageIsAtMost200Runes(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	before := f.CommitState(t, gid)

	resp := f.commit(t, f.Owner, bp.Body(nil).WithMain(recordChain()), strings.Repeat("说", 201)).
		MustReason(t, http.StatusUnprocessableEntity, "invalid_input")
	var body errorBody
	resp.JSON(t, &body)
	testutil.Eq(t, "errors", body.Errors, []errorDetail{{Location: "body.message", Message: "too_long"}})
	testutil.Eq(t, "database after 201 runes", f.CommitState(t, gid), before)

	msg := strings.Repeat("说", 200)
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(recordChain()), msg).Commit.ID
	rows := f.CommitRows(t, gid)
	testutil.Eq(t, "commits", len(rows), 1)
	testutil.Eq(t, "commit", rows[0].ID, c1)
	testutil.Eq(t, "message", rows[0].Message, msg)
}

func TestExecutionRunsTheHeadCommit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	mainID := bp.MainID(t, f, gid)

	recs := f.say(t, "第一条", 1)
	testutil.Eq(t, "record 1 commit_id", recs[0].CommitID, c1)
	d1 := f.record(t, recs[0].ID)
	testutil.Eq(t, "record 1 commit_id in the API", d1.CommitID, c1)
	testutil.Eq(t, "trace version", d1.Trace.V, 4)
	testutil.Eq(t, "trace commit", idOr0(d1.Trace.Commit), c1)
	testutil.Eq(t, "trace outcome", d1.Trace.Outcome, "ok")
	testutil.Eq(t, "trace main blueprint", d1.Trace.Main.Blueprint, recordsBlueprint(mainID, "main", "主蓝图", 1))
	testutil.Eq(t, "trace main steps", steps(d1), []stepView{{"message", "event_source", "ok"}, {"r1", "record_sink", "ok"}})

	c2 := f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	recs = f.say(t, "第二条", 2)
	testutil.Eq(t, "record commit_ids", []int64{recs[0].CommitID, recs[1].CommitID}, []int64{c1, c2})
	d2 := f.record(t, recs[1].ID)
	testutil.Eq(t, "trace 2 commit", idOr0(d2.Trace.Commit), c2)
	testutil.Eq(t, "trace 2 outcome", d2.Trace.Outcome, "ok")
	testutil.Eq(t, "trace 2 main blueprint", d2.Trace.Main.Blueprint, recordsBlueprint(mainID, "main", "主蓝图", 2))
	testutil.Eq(t, "trace 2 main steps", steps(d2), []stepView{{"message", "event_source", "ok"}, {"r2", "record_sink", "ok"}})
	testutil.Eq(t, "trace 1 commit after the second commit", idOr0(f.record(t, recs[0].ID).Trace.Commit), c1)
}

// The commit message is not content: a workspace equal to the head with only a new message writes
// no commit, and the message is dropped.
func TestC3_OnlyANewMessageWritesNothing(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	before := f.CommitState(t, gid)

	resp := f.commit(t, f.Owner, bp.Body(&c1).WithMain(recordChain()), "只改说明").MustStatus(t, http.StatusOK)
	testutil.Eq(t, "reason", resp.Reason, "")
	var r commitResult
	resp.JSON(t, &r)
	testutil.Eq(t, "commit", r.Commit, (*commitRef)(nil))
	testutil.Eq(t, "database", f.CommitState(t, gid), before)
	testutil.Eq(t, "commit rows", f.CommitRows(t, gid), []testutil.CommitRow{
		{ID: c1, Kind: "normal", By: ownerID, Created: "2026-12-30T08:00:00Z", Folders: `[]`, Wired: `["message"]`},
	})
}

// A node's position is part of the graph document: moving a node is a change the commit keeps, as
// a new version of the main blueprint.
func TestC4_OnlyMovingANodeTakesANewVersion(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	mainID := bp.MainID(t, f, gid)
	v1 := f.Versions(t, gid)[0].ID

	moved := recordChain()
	for i := range moved.Nodes {
		if moved.Nodes[i].ID == "r1" {
			moved.Nodes[i].Pos = [2]float64{517.5, -40}
		}
	}
	f.Clock.Set(t0.Add(time.Minute))
	resp := f.commit(t, f.Owner, bp.Body(&c1).WithMain(moved), "").MustStatus(t, http.StatusCreated)
	testutil.Eq(t, "reason", resp.Reason, "")
	var r commitResult
	resp.JSON(t, &r)
	c2 := f.HeadCommitID(t, gid)
	testutil.Eq(t, "response commit", *r.Commit, commitRef{
		ID: c2, CommittedBy: actorRef{TelegramID: ownerID, DisplayName: new("User 10")}, CreatedAt: "2026-12-30T08:01:00Z", Changed: []string{"main"},
	})

	vs := f.Versions(t, gid)
	testutil.Eq(t, "version rows", f.VersionRows(t, gid), []testutil.VersionRow{
		{ID: v1, Blueprint: mainID, Version: 1, SavedBy: ownerID, SavedAt: "2026-12-30T08:00:00Z"},
		{ID: vs[1].ID, Blueprint: mainID, Version: 2, SavedBy: ownerID, SavedAt: "2026-12-30T08:01:00Z"},
	})
	stored, err := blueprint.DecodeGraph([]byte(vs[1].Graph), true)
	if err != nil {
		t.Fatal(err)
	}
	pos := map[string][2]float64{}
	for _, n := range stored.Nodes {
		pos[n.ID] = n.Pos
	}
	testutil.Eq(t, "position of r1 in version 2", pos["r1"], [2]float64{517.5, -40})
	testutil.Eq(t, "stored graph of version 2", graphJSON(t, []byte(vs[1].Graph)), string(bp.JSON(moved)))
	testutil.Eq(t, "commit rows", f.CommitRows(t, gid), []testutil.CommitRow{
		{ID: c1, Kind: "normal", By: ownerID, Created: "2026-12-30T08:00:00Z", Superseded: "2026-12-30T08:01:00Z", Folders: `[]`, Wired: `["message"]`},
		{ID: c2, Parent: c1, Kind: "normal", By: ownerID, Created: "2026-12-30T08:01:00Z", Folders: `[]`, Wired: `["message"]`},
	})
	testutil.Eq(t, "item rows", f.ItemRows(t, gid), []testutil.ItemRow{
		{Commit: c1, Blueprint: mainID, Version: v1, Name: "主蓝图"},
		{Commit: c2, Blueprint: mainID, Version: vs[1].ID, Name: "主蓝图"},
	})
}

// C4, sub blueprint: renaming a sub blueprint is a change of the commit, not of its graph, so the
// new commit points at the version it already had.
func TestC4_RenamingASubBlueprintReusesItsVersion(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	sub := bp.Sub("adchk", bp.Message).Name("广告检测").Chain(bp.AddLabels("spam").Ref("x1"))
	main := bp.Chain(bp.Message, bp.Call("adchk"), bp.Record().Ref("r1"))
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(main).WithSub(sub), "").Commit.ID
	mainID := bp.MainID(t, f, gid)
	subID := bp.BlueprintID(t, f, gid, "adchk")
	vMain, vSub := f.VersionOf(t, gid, mainID, 1), f.VersionOf(t, gid, subID, 1)
	versions := f.VersionRows(t, gid)
	testutil.Eq(t, "version rows after the first commit", len(versions), 2)

	renamed := sub
	renamed.Name = "广告识别"
	f.Clock.Set(t0.Add(time.Minute))
	resp := f.commit(t, f.Owner, bp.Body(&c1).WithSub(renamed), "").MustStatus(t, http.StatusCreated)
	var r commitResult
	resp.JSON(t, &r)
	c2 := f.HeadCommitID(t, gid)
	testutil.Eq(t, "response commit", *r.Commit, commitRef{
		ID: c2, CommittedBy: actorRef{TelegramID: ownerID, DisplayName: new("User 10")}, CreatedAt: "2026-12-30T08:01:00Z", Changed: []string{"adchk"},
	})
	testutil.Eq(t, "version rows after the rename", f.VersionRows(t, gid), versions)
	// The order of the two blueprint rows is the commit's insert order, which nothing promises.
	testutil.Eq(t, "item rows", byCommitAndName(f.ItemRows(t, gid)), []testutil.ItemRow{
		{Commit: c1, Blueprint: mainID, Version: vMain, Name: "主蓝图"},
		{Commit: c1, Blueprint: subID, Version: vSub, Name: "广告检测"},
		{Commit: c2, Blueprint: mainID, Version: vMain, Name: "主蓝图"},
		{Commit: c2, Blueprint: subID, Version: vSub, Name: "广告识别"},
	})
	testutil.Eq(t, "blueprint rows", byKey(f.BlueprintRows(t, gid)), []testutil.BlueprintRow{
		{ID: subID, Key: "adchk", IsMain: "null", NextVersion: 2, Description: "", CreatedBy: ownerID},
		{ID: mainID, Key: "main", IsMain: "true", NextVersion: 2, Description: "", CreatedBy: ownerID},
	})
	testutil.Eq(t, "listed blueprints, by key", f.list(t).Blueprints, []listItem{
		{ID: subID, Key: "adchk", IsMain: false, Name: "广告识别", Folder: nil, Version: 1},
		{ID: mainID, Key: "main", IsMain: true, Name: "主蓝图", Folder: nil, Version: 1},
	})
}
