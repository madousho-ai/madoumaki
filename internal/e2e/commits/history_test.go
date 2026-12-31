//go:build integration

package commits_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

// ---- listBlueprintCommits ----

type historyItem struct {
	ID           int64    `json:"id"`
	Kind         string   `json:"kind"`
	CommittedBy  actorRef `json:"committed_by"`
	CreatedAt    string   `json:"created_at"`
	Message      string   `json:"message"`
	Changed      []string `json:"changed"`
	RestoredFrom *int64   `json:"restored_from"`
}

type historyPage struct {
	Items      []historyItem `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

// history reads one page of the commit history; limit 0 and cursor "" are left out of the query.
func (f *fixture) history(t *testing.T, c *testutil.Client, groupID int64, limit int, cursor string) historyPage {
	t.Helper()
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	p := testutil.GroupPath(groupID, "blueprint-commits")
	if len(q) > 0 {
		p += "?" + q.Encode()
	}
	return testutil.Do[historyPage](t, c, http.MethodGet, p, nil, http.StatusOK)
}

func owner() actorRef { return actorRef{TelegramID: ownerID, DisplayName: new("User 10")} }
func admin() actorRef { return actorRef{TelegramID: adminID, DisplayName: new("User 11")} }

// US4 场景 6: the history runs along first parents, newest first, a cursor page at a time; each entry
// has who, when, the kind, the message and which blueprints changed against its first parent.
func TestHistoryListsFirstParentsNewestFirst(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	testutil.Eq(t, "history before the first commit", f.history(t, f.Owner, gid, 0, ""), historyPage{Items: []historyItem{}})

	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(callMain()).WithSub(adSub()), "第一次").Commit.ID
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.mustCommit(t, f.Admin, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Call(adKey), bp.Record().Ref("r2"))), "改主蓝图").Commit.ID
	f.Clock.Set(t0.Add(2 * time.Minute))
	c3 := f.mustCommit(t, f.Owner, bp.Body(&c2).WithMain(recordChain()).WithDeleted(adKey), "").Commit.ID
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	mustCommitIn(t, f, other.ID, bp.Body(nil).WithMain(recordChain()))

	e1 := historyItem{ID: c1, Kind: "normal", CommittedBy: owner(), CreatedAt: "2026-12-30T08:00:00Z", Message: "第一次", Changed: []string{adKey, "main"}}
	e2 := historyItem{ID: c2, Kind: "normal", CommittedBy: admin(), CreatedAt: "2026-12-30T08:01:00Z", Message: "改主蓝图", Changed: []string{"main"}}
	e3 := historyItem{ID: c3, Kind: "normal", CommittedBy: owner(), CreatedAt: "2026-12-30T08:02:00Z", Message: "", Changed: []string{adKey, "main"}}

	testutil.Eq(t, "whole history", f.history(t, f.Admin, gid, 0, ""), historyPage{Items: []historyItem{e3, e2, e1}})

	// The cursor is opaque: only that following it gives the next page is promised.
	p1 := f.history(t, f.Owner, gid, 2, "")
	testutil.Eq(t, "first page items", p1.Items, []historyItem{e3, e2})
	if p1.NextCursor == nil {
		t.Fatalf("first page of 2 out of 3 has no next_cursor")
	}
	testutil.Eq(t, "second page", f.history(t, f.Owner, gid, 2, *p1.NextCursor), historyPage{Items: []historyItem{e1}})
	testutil.Eq(t, "exactly one page", f.history(t, f.Owner, gid, 3, ""), historyPage{Items: []historyItem{e3, e2, e1}})

	for _, c := range []struct {
		name string
		cl   *testutil.Client
	}{{"member", f.Member}, {"stranger", f.Login(t, strangerID)}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.cl.Get(t, f.path("blueprint-commits")).MustStatus(t, http.StatusNotFound)
		})
	}
}

// ---- diffBlueprintCommit ----

type fieldChange struct {
	Field  string          `json:"field"`
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
}

type nodeDiff struct {
	ID     string        `json:"id"`
	Kind   string        `json:"kind"`
	Change string        `json:"change"`
	Fields []fieldChange `json:"fields"`
}

type edgeDiff struct {
	From   string `json:"from"`
	Port   string `json:"port"`
	Change string `json:"change"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type blueprintDiff struct {
	Key    string        `json:"key"`
	Change string        `json:"change"`
	Fields []fieldChange `json:"fields"`
	Nodes  []nodeDiff    `json:"nodes"`
	Edges  []edgeDiff    `json:"edges"`
}

type commitDiff struct {
	Commit     commitRef       `json:"commit"`
	Parent     *int64          `json:"parent"`
	Blueprints []blueprintDiff `json:"blueprints"`
}

// What an added or removed node or blueprint lists field by field is how the diff walks the graph,
// so those are compared by identity only; a changed node is compared field by field.
type nodeHead struct{ ID, Kind, Change string }

type fieldView struct{ Field, Before, After string }

func compact(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatalf("compact %s: %v", raw, err)
	}
	return b.String()
}

func fieldViews(t *testing.T, fs []fieldChange) []fieldView {
	t.Helper()
	out := make([]fieldView, len(fs))
	for i, fc := range fs {
		out[i] = fieldView{fc.Field, compact(t, fc.Before), compact(t, fc.After)}
	}
	return out
}

func nodeHeads(d blueprintDiff) []nodeHead {
	out := make([]nodeHead, len(d.Nodes))
	for i, n := range d.Nodes {
		out[i] = nodeHead{n.ID, n.Kind, n.Change}
	}
	return out
}

func diffKeys(d commitDiff) []string {
	out := make([]string, len(d.Blueprints))
	for i, b := range d.Blueprints {
		out[i] = b.Key
	}
	return out
}

func (f *fixture) diff(t *testing.T, id int64) commitDiff {
	t.Helper()
	return testutil.Do[commitDiff](t, f.Admin, http.MethodGet, f.path("blueprint-commits", idStr(id), "diff"), nil, http.StatusOK)
}

// The diff of a commit against its first parent lists, per changed blueprint, the nodes added,
// removed and changed (with each changed field), the execution outputs whose target changed, and the
// blueprint's own fields such as its name; unchanged blueprints and nodes are left out.
func TestDiffListsChangedNodesEdgesAndFields(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	g1 := bp.Chain(bp.Message, bp.AddLabels("spam").Ref("l1"), bp.Record().Ref("r1"))
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(g1), "").Commit.ID

	f.Clock.Set(t0.Add(time.Minute))
	g2 := bp.Chain(bp.Message, bp.AddLabels("ad").Ref("l1"), bp.Delete().Ref("a1"))
	c2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithMain(g2).WithSub(adSub()), "").Commit.ID

	d2 := f.diff(t, c2)
	testutil.Eq(t, "diff 2 commit", d2.Commit, commitRef{ID: c2, CommittedBy: owner(), CreatedAt: "2026-12-30T08:01:00Z", Changed: []string{adKey, "main"}})
	testutil.Eq(t, "diff 2 parent", idOr0(d2.Parent), c1)
	testutil.Eq(t, "diff 2 blueprint keys", diffKeys(d2), []string{adKey, "main"})

	sub, main := d2.Blueprints[0], d2.Blueprints[1]
	testutil.Eq(t, "sub change", sub.Change, "added")
	testutil.Eq(t, "sub nodes", nodeHeads(sub), []nodeHead{{bp.StartID, "start", "added"}, {"x1", "add_labels", "added"}})
	testutil.Eq(t, "sub edges", sub.Edges, []edgeDiff{{From: bp.StartID, Port: "out", Change: "added", Before: "", After: "x1"}})

	testutil.Eq(t, "main change", main.Change, "changed")
	testutil.Eq(t, "main own fields", main.Fields, []fieldChange{})
	testutil.Eq(t, "main nodes", nodeHeads(main), []nodeHead{{"a1", "delete_message", "added"}, {"l1", "add_labels", "changed"}, {"r1", "record_sink", "removed"}})
	testutil.Eq(t, "changed fields of l1", fieldViews(t, main.Nodes[1].Fields), []fieldView{{"config/labels", `["spam"]`, `["ad"]`}})
	testutil.Eq(t, "main edges", main.Edges, []edgeDiff{{From: "l1", Port: "out", Change: "changed", Before: "r1", After: "a1"}})

	f.Clock.Set(t0.Add(2 * time.Minute))
	renamed := adSub()
	renamed.Name = "广告识别"
	c3 := f.mustCommit(t, f.Owner, bp.Body(&c2).WithSub(renamed), "").Commit.ID
	d3 := f.diff(t, c3)
	testutil.Eq(t, "diff 3 parent", idOr0(d3.Parent), c2)
	testutil.Eq(t, "diff 3 blueprint keys", diffKeys(d3), []string{adKey})
	testutil.Eq(t, "diff 3 sub change", d3.Blueprints[0].Change, "changed")
	testutil.Eq(t, "diff 3 sub fields", fieldViews(t, d3.Blueprints[0].Fields), []fieldView{{"name", `"广告检测"`, `"广告识别"`}})
	testutil.Eq(t, "diff 3 sub nodes", d3.Blueprints[0].Nodes, []nodeDiff{})
	testutil.Eq(t, "diff 3 sub edges", d3.Blueprints[0].Edges, []edgeDiff{})

	d1 := f.diff(t, c1)
	testutil.Eq(t, "diff 1 parent", d1.Parent, (*int64)(nil))
	// The first commit is compared with the set of a group that never committed: a main blueprint
	// with the three event sources only.
	testutil.Eq(t, "diff 1 blueprint keys", diffKeys(d1), []string{"main"})
	testutil.Eq(t, "diff 1 main change", d1.Blueprints[0].Change, "changed")
	testutil.Eq(t, "diff 1 main nodes", nodeHeads(d1.Blueprints[0]), []nodeHead{{"l1", "add_labels", "added"}, {"r1", "record_sink", "added"}})

	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	otherC1 := mustCommitIn(t, f, other.ID, bp.Body(nil).WithMain(recordChain()))
	f.Owner.Get(t, f.path("blueprint-commits", idStr(otherC1), "diff")).MustStatus(t, http.StatusNotFound)
	f.Owner.Get(t, f.path("blueprint-commits", "987654321", "diff")).MustStatus(t, http.StatusNotFound)
	f.Member.Get(t, f.path("blueprint-commits", idStr(c2), "diff")).MustStatus(t, http.StatusNotFound)
}

// ---- restoreBlueprintCommit ----

type restoreBody struct {
	SeenHead int64 `json:"seen_head"`
}

func (f *fixture) restore(t *testing.T, c *testutil.Client, groupID, commitID, seenHead int64) *testutil.Resp {
	t.Helper()
	return c.Post(t, testutil.GroupPath(groupID, "blueprint-commits", idStr(commitID), "restore"), restoreBody{SeenHead: seenHead})
}

// C24: going back to an old commit whose state still passes the check writes a restore commit on top
// of the head that points at the old commit's versions, writes no version, and runs from then on.
func TestC24_RestoreWritesARestoreCommitOnTheOldVersions(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(callMain()).WithSub(adSub()), "带广告检测").Commit.ID
	mainID, adID := bp.MainID(t, f, gid), bp.BlueprintID(t, f, gid, adKey)
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.mustCommit(t, f.Admin, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r2"))).WithDeleted(adKey), "去掉").Commit.ID
	vMain1, vAd1, vMain2 := f.VersionOf(t, gid, mainID, 1), f.VersionOf(t, gid, adID, 1), f.VersionOf(t, gid, mainID, 2)
	versions := f.VersionRows(t, gid)
	testutil.Eq(t, "versions before restoring", len(versions), 3)

	recs := f.say(t, "第一条", 1)
	d := f.record(t, recs[0].ID)
	testutil.Eq(t, "record before restoring", []any{d.CommitID, d.Trace.Labels, steps(d)},
		[]any{c2, []string{}, []stepView{{"message", "event_source", "ok"}, {"r2", "record_sink", "ok"}}})

	f.Clock.Set(t0.Add(2 * time.Minute))
	var r commitResult
	f.restore(t, f.Owner, gid, c1, c2).MustStatus(t, http.StatusCreated).JSON(t, &r)
	c3 := f.HeadCommitID(t, gid)
	testutil.Eq(t, "response commit", *r.Commit, commitRef{ID: c3, CommittedBy: owner(), CreatedAt: "2026-12-30T08:02:00Z", Changed: []string{adKey, "main"}})
	testutil.Eq(t, "commit rows", f.CommitRows(t, gid), []testutil.CommitRow{
		{ID: c1, Kind: "normal", By: ownerID, Message: "带广告检测", Created: "2026-12-30T08:00:00Z", Superseded: "2026-12-30T08:01:00Z", Folders: `[]`, Wired: `["message"]`},
		{ID: c2, Parent: c1, Kind: "normal", By: adminID, Message: "去掉", Created: "2026-12-30T08:01:00Z", Superseded: "2026-12-30T08:02:00Z", Folders: `[]`, Wired: `["message"]`},
		{ID: c3, Parent: c2, Kind: "restore", By: ownerID, Created: "2026-12-30T08:02:00Z", Folders: `[]`, Wired: `["message"]`, RestoredFrom: c1},
	})
	testutil.Eq(t, "item rows", byCommitAndName(f.ItemRows(t, gid)), byCommitAndName([]testutil.ItemRow{
		{Commit: c1, Blueprint: mainID, Version: vMain1, Name: "主蓝图"},
		{Commit: c1, Blueprint: adID, Version: vAd1, Name: "广告检测"},
		{Commit: c2, Blueprint: mainID, Version: vMain2, Name: "主蓝图"},
		{Commit: c3, Blueprint: mainID, Version: vMain1, Name: "主蓝图"},
		{Commit: c3, Blueprint: adID, Version: vAd1, Name: "广告检测"},
	}))
	testutil.Eq(t, "version rows", f.VersionRows(t, gid), versions)
	testutil.Eq(t, "blueprint rows", byKey(f.BlueprintRows(t, gid)), []testutil.BlueprintRow{
		{ID: adID, Key: adKey, IsMain: "null", NextVersion: 2, Description: "", CreatedBy: ownerID},
		{ID: mainID, Key: "main", IsMain: "true", NextVersion: 3, Description: "", CreatedBy: ownerID},
	})
	testutil.Eq(t, "history", f.history(t, f.Owner, gid, 0, "").Items, []historyItem{
		{ID: c3, Kind: "restore", CommittedBy: owner(), CreatedAt: "2026-12-30T08:02:00Z", Changed: []string{adKey, "main"}, RestoredFrom: &c1},
		{ID: c2, Kind: "normal", CommittedBy: admin(), CreatedAt: "2026-12-30T08:01:00Z", Message: "去掉", Changed: []string{adKey, "main"}},
		{ID: c1, Kind: "normal", CommittedBy: owner(), CreatedAt: "2026-12-30T08:00:00Z", Message: "带广告检测", Changed: []string{adKey, "main"}},
	})

	recs = f.say(t, "第二条", 2)
	d = f.record(t, recs[1].ID)
	testutil.Eq(t, "record after restoring", []any{d.CommitID, d.Trace.Labels, steps(d)},
		[]any{c3, []string{"spam"}, []stepView{{"message", "event_source", "ok"}, {"call1", "call_blueprint", "ok"}, {"r1", "record_sink", "ok"}}})
	testutil.Eq(t, "trace main blueprint after restoring", d.Trace.Main.Blueprint, recordsBlueprint(mainID, "main", "主蓝图", 1))
}

// C25: the head moved since the user looked at it, so going back is refused with head_moved and
// writes nothing; with the current head it goes through. Members, strangers, another group's commit
// and a missing one are 404.
func TestC25_RestoreOnAStaleSeenHeadIsRefused(t *testing.T) {
	// Not parallel: the subtests must run in order between the steps around them, which they would not
	// as parallel subtests, and tparallel wants a parallel test's subtests parallel too.
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	otherC1 := mustCommitIn(t, f, other.ID, bp.Body(nil).WithMain(recordChain()))
	f.Clock.Set(t0.Add(2 * time.Minute))
	before := f.CommitState(t, gid)

	f.restore(t, f.Owner, gid, c1, c1).MustReason(t, http.StatusConflict, "head_moved")
	testutil.Eq(t, "database after head_moved", f.CommitState(t, gid), before)

	for _, c := range []struct {
		name     string
		cl       *testutil.Client
		commitID int64
	}{
		{"member", f.Member, c1},
		{"stranger", f.Login(t, strangerID), c1},
		{"another group's commit", f.Owner, otherC1},
		{"no such commit", f.Owner, 987654321},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.restore(t, c.cl, gid, c.commitID, c2).MustStatus(t, http.StatusNotFound)
			testutil.Eq(t, "database", f.CommitState(t, gid), before)
		})
	}

	f.restore(t, f.Admin, gid, c1, c2).MustStatus(t, http.StatusCreated)
	rows := f.CommitRows(t, gid)
	testutil.Eq(t, "commits after restoring on the current head", len(rows), 3)
	testutil.Eq(t, "restore commit", []any{rows[2].Kind, rows[2].Parent, rows[2].RestoredFrom, rows[2].By}, []any{"restore", c2, c1, adminID})
}

type restoreInvalidBody struct {
	Status    int                        `json:"status"`
	Issues    map[string]blueprintIssues `json:"issues"`
	Workspace struct {
		Base       *int64 `json:"base"`
		Blueprints map[string]struct {
			Name   string          `json:"name"`
			Folder *string         `json:"folder"`
			Graph  json.RawMessage `json:"graph"`
		} `json:"blueprints"`
		Deleted []string          `json:"deleted"`
		Folders map[string]string `json:"folders"`
	} `json:"workspace"`
}

// C26: an old state that no longer passes the check (its platform LLM upstream is gone) is not
// committed; the 422 carries the problems and the old state as a workspace on top of the head, for
// the editor to load.
func TestC26_RestoreOfAStateThatNoLongerPassesIsRejectedWithIt(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	up, preset := f.PlatformUpstream(t, "p", fakellm.ProtocolJev, "http://127.0.0.1:9", fakellm.Key, "jev-latest")
	g1 := bp.Chain(bp.Message, bp.Decision(bp.Platform(up, preset), bp.YesNo("ad", "是广告吗")).Ref("d1"), bp.Record().Ref("r1"))
	c1 := f.commitMain(t, nil, g1)
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.commitMain(t, &c1, recordChain())
	f.Root(t).Delete(t, "/api/root/llm-upstreams/"+idStr(up)).MustStatus(t, http.StatusNoContent)
	f.Clock.Set(t0.Add(2 * time.Minute))
	before := f.CommitState(t, gid)

	var body restoreInvalidBody
	f.restore(t, f.Owner, gid, c1, c2).MustReason(t, http.StatusUnprocessableEntity, "graph_invalid").JSON(t, &body)
	testutil.Eq(t, "status in body", body.Status, http.StatusUnprocessableEntity)
	testutil.Eq(t, "blueprints with issues", len(body.Issues), 1)
	testutil.Eq(t, "main errors", body.Issues["main"].Errors, []problem{{Location: "nodes/d1/config/llm_upstream", Code: "llm_upstream_not_found"}})
	testutil.Eq(t, "workspace base", idOr0(body.Workspace.Base), c2)
	testutil.Eq(t, "workspace blueprint count", len(body.Workspace.Blueprints), 1)
	m := body.Workspace.Blueprints["main"]
	testutil.Eq(t, "workspace main", []any{m.Name, m.Folder}, []any{"主蓝图", (*string)(nil)})
	testutil.Eq(t, "workspace main graph", graphJSON(t, m.Graph), string(bp.JSON(g1)))
	testutil.Eq(t, "workspace deleted", body.Workspace.Deleted, []string{})
	testutil.Eq(t, "workspace folders", body.Workspace.Folders, map[string]string{})
	testutil.Eq(t, "database", f.CommitState(t, gid), before)
}

type blueprintSettingsList struct {
	MainDisabled bool `json:"main_disabled"`
	Blueprints   []struct {
		Key         string  `json:"key"`
		Description string  `json:"description"`
		DebugUntil  *string `json:"debug_until"`
	} `json:"blueprints"`
	Bypasses []string `json:"bypasses"`
}

// Bypass, main blueprint disabled, descriptions and debug mode are not part of a commit, so going
// back to an old commit takes none of them back: a bypass row the old state's node had stays gone
// (and one for a node the old state lacks is dropped like on any commit), the rest keep their
// current values.
func TestRestoreLeavesSwitchesAsTheyAre(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	described := "旧简介"
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).
		WithBlueprint(blueprint.MainKey, bp.WorkspaceBlueprint{Name: blueprint.DefaultMainName, Graph: callMain(), Description: &described}).
		WithSub(adSub()), "").Commit.ID
	mainID, adID := bp.MainID(t, f, gid), bp.BlueprintID(t, f, gid, adKey)
	f.Clock.Set(t0.Add(time.Minute))
	f.mustBypass(t, f.Owner, "call1", true)

	f.Clock.Set(t0.Add(2 * time.Minute))
	c2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Call(adKey).Ref("call2"), bp.Record().Ref("r1"))), "").Commit.ID
	testutil.Eq(t, "bypass rows after call1 left", f.BypassRows(t, gid), []testutil.BypassRow{})

	f.Clock.Set(t0.Add(3 * time.Minute))
	f.mustBypass(t, f.Owner, "call2", true)
	f.Owner.Put(t, f.path("main-blueprint", "disabled"), map[string]any{"disabled": true}).MustStatus(t, http.StatusOK)
	f.Owner.Patch(t, f.path("blueprints", idStr(mainID)), map[string]any{"description": "新简介", "debug": true}).MustStatus(t, http.StatusOK)
	set := testutil.Do[blueprintSettingsList](t, f.Owner, http.MethodGet, f.path("blueprints"), nil, http.StatusOK)
	testutil.Eq(t, "main disabled before restoring", set.MainDisabled, true)
	testutil.Eq(t, "bypasses before restoring", set.Bypasses, []string{"call2"})
	testutil.Eq(t, "debug mode before restoring", debugUntil(set), map[string]string{"main": "2026-12-31T08:03:00Z"})
	want := []testutil.BlueprintRow{
		{ID: adID, Key: adKey, IsMain: "null", NextVersion: 2, Description: "", CreatedBy: ownerID},
		{ID: mainID, Key: "main", IsMain: "true", NextVersion: 3, Description: "新简介", CreatedBy: ownerID},
	}
	testutil.Eq(t, "blueprint rows before restoring", byKey(f.BlueprintRows(t, gid)), want)

	f.Clock.Set(t0.Add(4 * time.Minute))
	f.restore(t, f.Owner, gid, c1, c2).MustStatus(t, http.StatusCreated)
	testutil.Eq(t, "bypass rows after restoring", f.BypassRows(t, gid), []testutil.BypassRow{})
	testutil.Eq(t, "blueprint rows after restoring", byKey(f.BlueprintRows(t, gid)), want)
	after := testutil.Do[blueprintSettingsList](t, f.Owner, http.MethodGet, f.path("blueprints"), nil, http.StatusOK)
	testutil.Eq(t, "main disabled after restoring", after.MainDisabled, true)
	testutil.Eq(t, "bypasses after restoring", after.Bypasses, []string{})
	testutil.Eq(t, "debug mode after restoring", debugUntil(after), map[string]string{"main": "2026-12-31T08:03:00Z"})
}

// debugUntil maps the key of each blueprint in debug mode to its debug_until.
func debugUntil(l blueprintSettingsList) map[string]string {
	out := map[string]string{}
	for _, b := range l.Blueprints {
		if b.DebugUntil != nil {
			out[b.Key] = *b.DebugUntil
		}
	}
	return out
}

// C23 through GC: once the base commit is cleaned up, check and commit on it are 410 base_gone and
// going back to it is 404; the head still works as a base.
func TestC23_BaseRemovedByGCIsGone(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.commitMain(t, &c1, bp.Chain(bp.Message, bp.Record().Ref("r2")))
	f.Clock.Set(t0.Add(time.Minute + 8*24*time.Hour))
	testutil.Eq(t, "gc", f.runGC(t, f.Owner, gid), gcCounts{Commits: 1, Versions: 1})
	before := f.CommitState(t, gid)

	stale := bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r3")))
	f.Owner.Post(t, f.path("blueprint-check"), stale).MustReason(t, http.StatusGone, "base_gone")
	f.commit(t, f.Owner, stale, "").MustReason(t, http.StatusGone, "base_gone")
	f.restore(t, f.Owner, gid, c1, c2).MustStatus(t, http.StatusNotFound)
	testutil.Eq(t, "database", f.CommitState(t, gid), before)

	f.mustCommit(t, f.Owner, bp.Body(&c2).WithMain(bp.Chain(bp.Message, bp.Record().Ref("r3"))), "")
}
