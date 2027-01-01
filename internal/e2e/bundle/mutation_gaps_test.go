//go:build integration

package bundle_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/authz"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// H9 for a fragment: a fragment that calls nothing reads no blueprint row of its own group, so only the
// commit lookup keeps another group's commit out. Control: the commit exports from its own group.
func TestH9_FragmentExportOfAnotherGroupsCommitIsNotFound(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	other := f.ServeGroup(t, testutil.GroupOptions{Owner: ownerID})
	cOther := commitIn(t, f.Owner, other.ID, commitBody(t, bp.Body(nil).WithMain(recordChain()), nil))
	f.commit(t, f.Owner, bp.Body(nil).WithMain(recordChain()))

	req := exportReq{Commit: cOther, Kind: "fragment", Nodes: []string{"r1"}}
	exportIn(t, f.Owner, f.Group.ID, req).MustStatus(t, http.StatusNotFound)
	exportIn(t, f.Owner, other.ID, req).MustStatus(t, http.StatusOK)
}

// The fragment's event is that of the first chosen node in the main blueprint's node order, not in the
// order the request lists them: here c1 (message) comes before l2 (member join) in the graph, so l2 is
// the one reported even though the request names it first.
func TestH10_FragmentEventsFollowTheMainBlueprintsNodeOrder(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(bp.Main(
		bp.On(bp.Message, bp.Condition("true").Ref("c1"), bp.Record().Ref("r1")),
		bp.On(bp.MemberJoin, bp.AddLabels("j").Ref("l2"), bp.Record().Ref("r2")))))

	testutil.Eq(t, "l2 named first", problems(t, exportIn(t, f.Owner, f.Group.ID, exportReq{Commit: c1, Kind: "fragment", Nodes: []string{"l2", "c1"}}), "fragment_events"),
		[]problem{{"nodes/l2", "event_mixed", "member_join"}})
}

// imported is in bundle_key order, whatever order the rows were created in: ka (created first) came
// from z9, kb from a1.
func TestImportPreviewListsImportedBlueprintsInBundleKeyOrder(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := commitIn(t, f.Owner, gid, commitBody(t, bp.Body(nil).WithMain(recordChain()).WithSub(sub("ka", "甲")), map[string]bundleRef{"ka": {ID: bundleX, Key: "z9"}}))
	f.Clock.Set(t0.Add(time.Minute))
	commitIn(t, f.Owner, gid, commitBody(t, bp.Body(&c1).WithSub(sub("kb", "乙")), map[string]bundleRef{"kb": {ID: bundleX, Key: "a1"}}))

	testutil.Eq(t, "imported", mustPreview(t, f.Owner, gid, previewReq{BundleID: bundleX}).Imported, []importedItem{
		{BundleKey: "a1", ID: bp.BlueprintID(t, f, gid, "kb"), Key: "kb", Name: "乙"},
		{BundleKey: "z9", ID: bp.BlueprintID(t, f, gid, "ka"), Key: "ka", Name: "甲"},
	})
}

// A workspace blueprint's bundle ref needs both parts, each 1 to 64 characters; a bad one writes
// nothing. Control: 64 characters commit and are recorded.
func TestACommitRefusesABadBundleRef(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(recordChain()))
	before := f.CommitState(t, gid)
	w := bp.Body(&c1).WithSub(sub("kx", "导入的"))
	post := func(ref bundleRef) *testutil.Resp {
		return f.Owner.Post(t, f.path("blueprint-commits"), commitBody(t, w, map[string]bundleRef{"kx": ref}))
	}

	testutil.Eq(t, "empty id", problems(t, post(bundleRef{ID: "", Key: "b1"}), "invalid_input"),
		[]problem{{Location: "body.blueprints/kx/bundle/id", Code: "required"}})
	testutil.Eq(t, "empty key", problems(t, post(bundleRef{ID: bundleX, Key: ""}), "invalid_input"),
		[]problem{{Location: "body.blueprints/kx/bundle/key", Code: "required"}})
	post(bundleRef{ID: strings.Repeat("i", 65), Key: "b1"}).MustStatus(t, http.StatusUnprocessableEntity)
	post(bundleRef{ID: bundleX, Key: strings.Repeat("k", 65)}).MustStatus(t, http.StatusUnprocessableEntity)
	testutil.Eq(t, "nothing written", f.CommitState(t, gid), before)

	commitIn(t, f.Owner, gid, commitBody(t, w, map[string]bundleRef{"kx": {ID: strings.Repeat("i", 64), Key: strings.Repeat("k", 64)}}))
	testutil.Eq(t, "bundle rows", bundleRows(t, f.AppEnv, gid), []bundleRow{
		{Key: "kx", BundleID: strings.Repeat("i", 64), BundleKey: strings.Repeat("k", 64)},
		{Key: "main"},
	})
}

// contracts/http-ui.md §1: export needs 「看」, the import preview 「管」. Every admin type has both, so the
// test narrows group.blueprints.manage to the owner for its app, like H12 (not in parallel). The admin
// still exports but may no longer preview; the owner does both.
func TestExportNeedsViewAndImportPreviewNeedsManage(t *testing.T) {
	was := authz.Table[authz.ActionGroupBlueprintsManage]
	authz.Table[authz.ActionGroupBlueprintsManage] = authz.Entry{Types: []string{store.AdminTypeOwner}}
	t.Cleanup(func() { authz.Table[authz.ActionGroupBlueprintsManage] = was })
	f := start(t, nil)
	gid := f.Group.ID
	c1 := f.commit(t, f.Owner, bp.Body(nil).WithMain(recordChain()))

	exportIn(t, f.Admin, gid, exportReq{Commit: c1, Kind: "group"}).MustStatus(t, http.StatusOK)
	previewIn(t, f.Admin, gid, previewReq{BundleID: bundleX}).MustStatus(t, http.StatusForbidden)
	testutil.Eq(t, "owner's preview", mustPreview(t, f.Owner, gid, previewReq{BundleID: bundleX}), previewAnswer{KVCollisions: []string{}, Imported: []importedItem{}})
}
