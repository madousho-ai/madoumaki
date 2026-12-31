//go:build integration

package commits_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// T113: committing on a stale base merges (contracts/commits.md §1, §3, §6 C6, C7, C22) or answers 409
// conflict with the §3.4 body.

// ---- 409 conflict body (§3.4) ----

type mergeActor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type mergeHead struct {
	ID int64      `json:"id"`
	By mergeActor `json:"by"`
	At string     `json:"at"`
}

type mergeConflict struct {
	ID        string          `json:"id"`
	Blueprint string          `json:"blueprint"`
	Node      string          `json:"node"`
	Path      string          `json:"path"`
	Base      json.RawMessage `json:"base"`
	Theirs    json.RawMessage `json:"theirs"`
	Mine      json.RawMessage `json:"mine"`
	By        mergeActor      `json:"by"`
}

type mergeWorkspace struct {
	Base       *int64 `json:"base"`
	Blueprints map[string]struct {
		Name   string          `json:"name"`
		Folder *string         `json:"folder"`
		Graph  json.RawMessage `json:"graph"`
	} `json:"blueprints"`
	Deleted []string          `json:"deleted"`
	Folders map[string]string `json:"folders"`
}

type mergeRenamed struct {
	Blueprint string `json:"blueprint"`
	Kind      string `json:"kind"`
	From      string `json:"from"`
	To        string `json:"to"`
}

type conflictBody struct {
	Head      mergeHead                  `json:"head"`
	Workspace mergeWorkspace             `json:"workspace"`
	Conflicts []mergeConflict            `json:"conflicts"`
	Issues    map[string]blueprintIssues `json:"issues"`
	Renamed   []mergeRenamed             `json:"renamed"`
}

// mergeHistoryItem is a history entry with the "mine" commit P a merge commit carries.
type mergeHistoryItem struct {
	ID      int64             `json:"id"`
	Kind    string            `json:"kind"`
	Changed []string          `json:"changed"`
	Mine    *mergeHistoryItem `json:"mine"`
}

func compactJSON(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatalf("compact %s: %v", raw, err)
	}
	return b.String()
}

// condMain is message → c1 (expr; yes → r1).
func condMain(expr string) blueprint.Graph {
	return bp.Chain(bp.Message, bp.Condition(expr).Ref("c1"), bp.Record().Ref("r1"))
}

func nodeConfig(t *testing.T, g blueprint.Graph, id string) string {
	t.Helper()
	for _, n := range g.Nodes {
		if n.ID == id {
			return compactJSON(t, n.Config)
		}
	}
	t.Fatalf("no node %s", id)
	return ""
}

// labelNodes are n add-labels nodes with refs prefix1 … prefixn, one after another.
func labelNodes(prefix string, n int) []bp.Node {
	out := make([]bp.Node, n)
	for i := range out {
		out[i] = bp.AddLabels("x").Ref(prefix + idStr(int64(i+1)))
	}
	return out
}

// C6: two sessions commit on one base at the same time. One fast-forwards; the other merges (both
// changes are mergeable) or is refused with 409; never do both fast-forward on the base.
func TestC6_ConcurrentCommitsOnOneBaseNeverBothFastForward(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(callMain()).WithSub(adSub()), "").Commit.ID
	f.Clock.Set(t0.Add(time.Minute))
	ownerBody := bp.Body(&c1).WithSub(bp.Sub(adKey, bp.Message).Name("广告检测").Chain(bp.AddLabels("ad").Ref("x1"))).WithMessage("")
	adminBody := bp.Body(&c1).WithMain(bp.Chain(bp.Message, bp.Call(adKey), bp.AddLabels("m"), bp.Record().Ref("r1"))).WithMessage("")

	var wg sync.WaitGroup
	go1 := make(chan struct{})
	statuses := make([]int, 2)
	for i, c := range []struct {
		cl   *testutil.Client
		body any
	}{{f.Owner, ownerBody}, {f.Admin, adminBody}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-go1
			statuses[i] = c.cl.Post(t, f.path("blueprint-commits"), c.body).Status
		}()
	}
	close(go1)
	wg.Wait()
	slices.Sort(statuses)

	// The shape of what the two commits left, without their IDs: kind, which commit is the parent, the
	// merge parent, and whether the commit is the head.
	rows := f.CommitRows(t, gid)
	head := f.HeadCommitID(t, gid)
	name := map[int64]string{0: "-", c1: "c1"}
	shape := []string{}
	for _, r := range rows[1:] {
		switch {
		case r.Kind == "normal" && r.Parent == c1:
			name[r.ID] = "fast"
		case r.Kind == "mine":
			name[r.ID] = "P"
		default:
			name[r.ID] = r.Kind
		}
	}
	for _, r := range rows[1:] {
		s := name[r.ID] + " parent " + name[r.Parent] + " merge parent " + name[r.MergeParent]
		if r.ID == head {
			s += " head"
		}
		shape = append(shape, s)
	}
	t.Logf("statuses %v, commits after c1 %q", statuses, shape)
	merged := []string{"fast parent c1 merge parent -", "P parent c1 merge parent -", "merge parent fast merge parent P head"}
	refused := []string{"fast parent c1 merge parent - head"}
	switch {
	case slices.Equal(statuses, []int{201, 201}) && slices.Equal(shape, merged):
	case slices.Equal(statuses, []int{201, 409}) && slices.Equal(shape, refused):
	default:
		t.Fatalf("statuses %v, commits after c1 %q; want [201 201] with %q, or [201 409] with %q", statuses, shape, merged, refused)
	}
}

// C7: a mergeable commit on a stale base writes P (kind mine, parent B, superseded at once) and then
// the merge commit (parent H, merge parent P), which becomes the head and runs both changes.
func TestC7_MergeWritesMineThenAMergeCommit(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.mustCommit(t, f.Owner, bp.Body(nil).WithMain(callMain()).WithSub(adSub()), "").Commit.ID
	mainID, adID := bp.MainID(t, f, gid), bp.BlueprintID(t, f, gid, adKey)
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.mustCommit(t, f.Owner, bp.Body(&c1).WithSub(bp.Sub(adKey, bp.Message).Name("广告检测").Chain(bp.AddLabels("ad").Ref("x1"))), "").Commit.ID
	vAd1, vAd2, vMain1 := f.VersionOf(t, gid, adID, 1), f.VersionOf(t, gid, adID, 2), f.VersionOf(t, gid, mainID, 1)

	f.Clock.Set(t0.Add(2 * time.Minute))
	mine := bp.Chain(bp.Message, bp.Call(adKey), bp.AddLabels("m"), bp.Record().Ref("r1"))
	var r commitResult
	f.commit(t, f.Admin, bp.Body(&c1).WithMain(mine), "").MustStatus(t, http.StatusCreated).JSON(t, &r)

	rows := f.CommitRows(t, gid)
	if len(rows) != 4 {
		t.Fatalf("commit rows %+v; want c1, c2, P, the merge commit", rows)
	}
	p, m := rows[2].ID, rows[3].ID
	testutil.Eq(t, "response commit", *r.Commit, commitRef{ID: m, CommittedBy: admin(), CreatedAt: "2026-12-30T08:02:00Z", Changed: []string{"main"}})
	testutil.Eq(t, "head", f.HeadCommitID(t, gid), m)
	testutil.Eq(t, "commit rows", rows, []testutil.CommitRow{
		{ID: c1, Kind: "normal", By: ownerID, Created: "2026-12-30T08:00:00Z", Superseded: "2026-12-30T08:01:00Z", Folders: `[]`, Wired: `["message"]`},
		{ID: c2, Parent: c1, Kind: "normal", By: ownerID, Created: "2026-12-30T08:01:00Z", Superseded: "2026-12-30T08:02:00Z", Folders: `[]`, Wired: `["message"]`},
		{ID: p, Parent: c1, Kind: "mine", By: adminID, Created: "2026-12-30T08:02:00Z", Superseded: "2026-12-30T08:02:00Z", Folders: `[]`, Wired: `["message"]`},
		{ID: m, Parent: c2, MergeParent: p, Kind: "merge", By: adminID, Created: "2026-12-30T08:02:00Z", Folders: `[]`, Wired: `["message"]`},
	})

	versionOf := map[[2]int64]int64{}
	for _, it := range f.ItemRows(t, gid) {
		versionOf[[2]int64{it.Commit, it.Blueprint}] = it.Version
	}
	testutil.Eq(t, "sub blueprint versions of P and the merge commit", []int64{versionOf[[2]int64{p, adID}], versionOf[[2]int64{m, adID}]}, []int64{vAd1, vAd2})
	if v := versionOf[[2]int64{p, mainID}]; v == vMain1 || v == 0 {
		t.Fatalf("P's main blueprint version = %d; want a new version, not c1's %d", v, vMain1)
	}
	for _, id := range []int64{p, m} {
		d := testutil.Do[commitDetail](t, f.Owner, http.MethodGet, f.path("blueprint-commits", idStr(id)), nil, http.StatusOK)
		for _, b := range d.Blueprints {
			if b.Key == "main" {
				testutil.Eq(t, "main blueprint of commit "+idStr(id), graphJSON(t, b.Graph), string(bp.JSON(mine)))
			}
		}
	}

	type historyPageM struct {
		Items []mergeHistoryItem `json:"items"`
	}
	h := testutil.Do[historyPageM](t, f.Owner, http.MethodGet, f.path("blueprint-commits"), nil, http.StatusOK)
	testutil.Eq(t, "history", h.Items, []mergeHistoryItem{
		{ID: m, Kind: "merge", Changed: []string{"main"}, Mine: &mergeHistoryItem{ID: p, Kind: "mine", Changed: []string{"main"}}},
		{ID: c2, Kind: "normal", Changed: []string{adKey}},
		{ID: c1, Kind: "normal", Changed: []string{adKey, "main"}},
	})

	recs := f.say(t, "合并后", 1)
	d := f.record(t, recs[0].ID)
	testutil.Eq(t, "record of the merged head", []any{d.CommitID, d.Trace.Labels}, []any{m, []string{"ad", "m"}})
}

// C22: the two sides merge path by path, but the merged main blueprint has 52 nodes, over the limit
// of 50 that each side kept: 409 conflict with issues and no conflicts, and nothing is written.
func TestC22_MergeThatFailsTheCheckIsAConflictWithIssues(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, recordChain())
	f.Clock.Set(t0.Add(time.Minute))
	theirs := bp.Main(bp.On(bp.Message, bp.Record().Ref("r1")), bp.On(bp.MemberJoin, labelNodes("lh", 24)...))
	f.commitMain(t, &c1, theirs)
	f.Clock.Set(t0.Add(2 * time.Minute))
	before := f.CommitState(t, gid)

	mine := bp.Chain(bp.Message, append([]bp.Node{bp.Record().Ref("r1")}, labelNodes("lm", 24)...)...)
	var body conflictBody
	f.commit(t, f.Admin, bp.Body(&c1).WithMain(mine), "").MustReason(t, http.StatusConflict, "conflict").JSON(t, &body)
	testutil.Eq(t, "conflicts", body.Conflicts, []mergeConflict{})
	testutil.Eq(t, "main blueprint errors", body.Issues["main"].Errors, []problem{{Location: "graph", Code: "too_many_nodes"}})
	testutil.Eq(t, "database", f.CommitState(t, gid), before)
}

// C11 over HTTP, with the §3.4 body: the head, the half-merged workspace on top of it holding my value
// at the conflict, the conflict with base / theirs / mine and who committed theirs. Committing the
// resolved workspace on the head is a plain fast-forward.
func TestConflictBodyAndCommittingTheResolvedWorkspace(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, condMain("evt.sender.is_admin"))
	f.Clock.Set(t0.Add(time.Minute))
	c2 := f.commitMain(t, &c1, condMain("evt.sender.is_bot"))
	f.Clock.Set(t0.Add(2 * time.Minute))
	before := f.CommitState(t, gid)

	var body conflictBody
	f.commit(t, f.Admin, bp.Body(&c1).WithMain(condMain(`evt.message.text == "hi"`)), "").
		MustReason(t, http.StatusConflict, "conflict").JSON(t, &body)
	testutil.Eq(t, "database", f.CommitState(t, gid), before)
	testutil.Eq(t, "head", body.Head, mergeHead{ID: c2, By: mergeActor{ID: ownerID, Name: "User 10"}, At: "2026-12-30T08:01:00Z"})

	if len(body.Conflicts) != 1 || body.Conflicts[0].ID == "" {
		t.Fatalf("conflicts %+v; want one, with an id", body.Conflicts)
	}
	c := body.Conflicts[0]
	testutil.Eq(t, "conflict", []any{c.Blueprint, c.Node, c.Path, compactJSON(t, c.Base), compactJSON(t, c.Theirs), compactJSON(t, c.Mine), c.By},
		[]any{"main", "c1", "config.expr", `"evt.sender.is_admin"`, `"evt.sender.is_bot"`, `"evt.message.text == \"hi\""`, mergeActor{ID: ownerID, Name: "User 10"}})
	testutil.Eq(t, "issues", len(body.Issues), 0)
	testutil.Eq(t, "renamed", body.Renamed, []mergeRenamed{})

	ws := body.Workspace
	keys := []string{}
	for k := range ws.Blueprints {
		keys = append(keys, k)
	}
	testutil.Eq(t, "workspace base, blueprints, deleted, folders", []any{idOr0(ws.Base), keys, ws.Deleted, ws.Folders},
		[]any{c2, []string{"main"}, []string{}, map[string]string{}})
	g, err := blueprint.DecodeGraph(ws.Blueprints["main"].Graph, true)
	if err != nil {
		t.Fatal(err)
	}
	testutil.Eq(t, "c1 in the workspace", nodeConfig(t, g, "c1"), `{"expr":"evt.message.text == \"hi\""}`)

	for i := range g.Nodes {
		if g.Nodes[i].ID == "c1" {
			g.Nodes[i].Config = json.RawMessage(`{"expr":"evt.sender.is_bot && evt.message.text == \"hi\""}`)
		}
	}
	f.Clock.Set(t0.Add(3 * time.Minute))
	r := f.mustCommit(t, f.Admin, bp.Body(ws.Base).WithMain(g), "")
	rows := f.CommitRows(t, gid)
	testutil.Eq(t, "commit after resolving", rows[len(rows)-1], testutil.CommitRow{
		ID: r.Commit.ID, Parent: c2, Kind: "normal", By: adminID, Created: "2026-12-30T08:03:00Z", Folders: `[]`, Wired: `["message"]`,
	})
	testutil.Eq(t, "commits", len(rows), 3)
}

// A stale base whose only change the head already has: the merged candidate equals the head, so 200
// and no commit (§1 ④ applies to the merge result too).
func TestStaleBaseWithTheHeadsOwnChangeWritesNothing(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commitMain(t, nil, condMain("evt.sender.is_admin"))
	f.Clock.Set(t0.Add(time.Minute))
	f.commitMain(t, &c1, condMain("evt.sender.is_bot"))
	f.Clock.Set(t0.Add(2 * time.Minute))
	before := f.CommitState(t, gid)

	var r commitResult
	f.commit(t, f.Admin, bp.Body(&c1).WithMain(condMain("evt.sender.is_bot")), "").MustStatus(t, http.StatusOK).JSON(t, &r)
	testutil.Eq(t, "commit", r.Commit, (*commitRef)(nil))
	testutil.Eq(t, "database", f.CommitState(t, gid), before)
}
